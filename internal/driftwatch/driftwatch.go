// Package driftwatch checks the live dhcpd.conf against the draft's base
// whenever the file changes, records the result and announces it.
package driftwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/events"
	"github.com/oraclepython/mooring/internal/filewatch"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// Resolve reasons for CheckAfter.
const (
	ReasonDeployment = "deployment"
	ReasonEditBack   = "edit-back"
)

// Checker is the conf drift check shared by the watcher and start-up.
type Checker struct {
	Store    store.Store
	Pipeline *draft.Pipeline // Revision(ctx, id), Deploying()
	ReadLive func() ([]byte, error)
	Hub      *events.Hub // nil: nothing is published
	// OnRecord, when set, is called with each stored record (after the
	// resolve, before the hub publish); not for an unchanged check.
	OnRecord func(store.DriftEvent)
	Log      *slog.Logger
	Now      func() time.Time // nil: time.Now
	// Path is the live file, for the inode in the record; Start sets it
	// when empty. Empty: inode 0.
	Path string

	mu sync.Mutex
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

// Check reads the live file and classifies it against the draft's base:
// clear, reformatted, unparseable or drift. It records a store.DriftEvent
// and publishes an events.Event{Name: "drift"} only when the kind, the live
// SHA-256 or the base revision differs from the current record (or there is
// none). It returns the current event. A transition to clear or reformatted
// from drift or unparseable resolves the open events as "edit-back".
func (c *Checker) Check(ctx context.Context) (store.DriftEvent, error) {
	return c.check(ctx, ReasonEditBack)
}

// CheckAfter is Check for a trigger other than the file itself; reason
// ("deployment" or "edit-back") is what a resulting resolve is recorded as.
// Errors are logged.
func (c *Checker) CheckAfter(ctx context.Context, reason string) {
	if _, err := c.check(ctx, reason); err != nil && c.Log != nil {
		c.Log.Warn("drift check failed", "err", err)
	}
}

func (c *Checker) check(ctx context.Context, reason string) (store.DriftEvent, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := c.ReadLive()
	if err != nil {
		return store.DriftEvent{}, fmt.Errorf("drift check: read live file: %w", err)
	}
	dr, err := c.Store.Draft(ctx)
	if err != nil {
		return store.DriftEvent{}, fmt.Errorf("drift check: draft: %w", err)
	}
	rev, err := c.Store.Revision(ctx, dr.BaseID)
	if err != nil {
		return store.DriftEvent{}, fmt.Errorf("drift check: base revision: %w", err)
	}
	sum := sha256.Sum256(b)
	ev := store.DriftEvent{LiveSHA256: hex.EncodeToString(sum[:]), BaseRevision: dr.BaseID, DetectedAt: c.now()}
	if c.Path != "" {
		if fi, err := os.Stat(c.Path); err == nil {
			ev.Inode = filewatch.StatOf(fi).Inode
		}
	}
	if err := c.classify(ctx, &ev, b, dr.BaseID, rev.RenderedSHA256); err != nil {
		return store.DriftEvent{}, err
	}
	prev, err := c.Store.DriftCurrent(ctx)
	if c.Pipeline.Deploying() { // a deployment began mid-check: the reads may be half old, half new
		if errors.Is(err, store.ErrNotFound) {
			return store.DriftEvent{}, nil
		}
		return prev, err
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return store.DriftEvent{}, fmt.Errorf("drift check: current: %w", err)
	default:
		if prev.Kind == ev.Kind && prev.LiveSHA256 == ev.LiveSHA256 && prev.BaseRevision == ev.BaseRevision {
			return prev, nil
		}
	}
	// the record and the resolve of what it ends are one write: a failure
	// stores neither, and the next check does both
	resolveBy := ""
	open := prev.Kind == store.DriftDrift || prev.Kind == store.DriftUnparseable
	if open && (ev.Kind == store.DriftClear || ev.Kind == store.DriftReformatted) {
		resolveBy = reason
	}
	rec, err := c.Store.DriftRecord(ctx, ev, resolveBy)
	if err != nil {
		return store.DriftEvent{}, fmt.Errorf("drift check: record: %w", err)
	}
	if c.OnRecord != nil {
		c.OnRecord(rec)
	}
	if c.Hub != nil {
		c.Hub.Publish(events.Event{Name: "drift", Data: eventData(rec)})
	}
	return rec, nil
}

func (c *Checker) classify(ctx context.Context, ev *store.DriftEvent, b []byte, baseID, renderedSHA string) error {
	if ev.LiveSHA256 == renderedSHA {
		ev.Kind = store.DriftClear
		return nil
	}
	base, _, err := c.Pipeline.Revision(ctx, baseID)
	if err != nil {
		return fmt.Errorf("drift check: base model: %w", err)
	}
	lm, _, perr := model.FromFile(string(b))
	if perr != nil {
		ev.Kind, ev.ParseError = store.DriftUnparseable, draft.ParseErrorText(perr)
		return nil
	}
	eq, err := live.ModelsEqual(base, lm)
	if err != nil {
		return fmt.Errorf("drift check: compare: %w", err)
	}
	if eq {
		ev.Kind = store.DriftReformatted
		return nil
	}
	ev.Kind = store.DriftDrift
	sem, err := draft.MaskedSemanticDiff(base, lm)
	if err != nil {
		return fmt.Errorf("drift check: diff: %w", err)
	}
	if ev.Diff, err = json.Marshal(sem); err != nil {
		return err
	}
	if ev.Changed, err = draft.DriftChanges(base, lm); err != nil {
		return fmt.Errorf("drift check: changed: %w", err)
	}
	return nil
}

func eventData(e store.DriftEvent) map[string]any {
	var sum string
	switch e.Kind {
	case store.DriftDrift:
		sum = "dhcpd.conf changed at " + e.DetectedAt.UTC().Format("15:04") + " UTC, not by Mooring"
	case store.DriftUnparseable:
		sum = "dhcpd.conf does not parse: " + e.ParseError
	default:
		sum = "dhcpd.conf matches the last deployment"
	}
	return map[string]any{"id": e.ID, "kind": string(e.Kind), "detected_at": e.DetectedAt.UTC().Format(time.RFC3339),
		"summary": sum, "changed_count": len(e.Changed)}
}

// Watcher implements filewatch.Handler for dhcpd.conf.
type Watcher struct {
	C *Checker

	mu      sync.Mutex
	lastErr string
}

// Changed checks the file, unless a Mooring deployment is running: that
// one's end triggers the check.
// It returns false when the check failed, so filewatch retries it.
func (w *Watcher) Changed(ctx context.Context, _ filewatch.Stat) bool { return w.run(ctx) }

// Rearmed checks the file again after the watch was re-established.
func (w *Watcher) Rearmed(ctx context.Context) bool { return w.run(ctx) }

func (w *Watcher) run(ctx context.Context) bool {
	if w.C.Pipeline.Deploying() {
		return true // the deploy-end hook re-checks
	}
	_, err := w.C.Check(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil {
		w.lastErr = ""
		return true
	}
	if msg := err.Error(); msg != w.lastErr && w.C.Log != nil { // log a repeating failure once
		w.lastErr = msg
		w.C.Log.Warn("drift check failed", "err", err)
	}
	return false
}

// HookDeployEnd registers the base-change hook: CheckAfter with the hook's
// reason ("deployment" or "reconcile"); a restart and an exclusive hold write
// no live file, so what it finds put back is ReasonEditBack. Call it before the server serves;
// Pipeline.OnDeployEnd is not safe to call concurrently with Deploy.
func (c *Checker) HookDeployEnd(ctx context.Context) {
	c.Pipeline.OnDeployEnd(func(reason string) {
		if reason == draft.KindRestart || reason == draft.KindExclusive {
			reason = ReasonEditBack
		}
		if !c.Pipeline.Deploying() {
			c.CheckAfter(ctx, reason)
		}
	})
}

// Start runs filewatch.Run on dir/file until ctx ends; the first Check runs
// once the watch is armed and the initial stat captured (Options.OnStart).
func Start(ctx context.Context, c *Checker, dir, file string, opt filewatch.Options) error {
	if c.Path == "" {
		c.Path = filepath.Join(dir, file)
	}
	w := &Watcher{C: c}
	opt.OnStart = func(ctx context.Context) bool { return w.run(ctx) }
	return filewatch.Run(ctx, dir, file, w, opt)
}
