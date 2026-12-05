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
	"strings"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/conf/equiv"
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
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return store.DriftEvent{}, fmt.Errorf("drift check: current: %w", err)
	default:
		if prev.Kind == ev.Kind && prev.LiveSHA256 == ev.LiveSHA256 && prev.BaseRevision == ev.BaseRevision {
			return prev, nil
		}
	}
	rec, err := c.Store.DriftRecord(ctx, ev)
	if err != nil {
		return store.DriftEvent{}, fmt.Errorf("drift check: record: %w", err)
	}
	open := prev.Kind == store.DriftDrift || prev.Kind == store.DriftUnparseable
	if open && (rec.Kind == store.DriftClear || rec.Kind == store.DriftReformatted) {
		if _, err := c.Store.DriftResolve(ctx, reason); err != nil {
			return rec, fmt.Errorf("drift check: resolve: %w", err)
		}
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
	if ev.Changed, err = changed(base, lm); err != nil {
		return fmt.Errorf("drift check: changed: %w", err)
	}
	return nil
}

// changed lists the entities and fields the semantic diff from base to lm
// touches, in diff order without repeats. entity_id is the entity holding the
// path (in lm for an added item, else in base), "" for the global scope;
// field is the path after the entity's anchor.
func changed(base, lm *model.Model) ([]store.DriftChange, error) {
	cs, err := draft.SemanticDiff(base, lm)
	if err != nil {
		return nil, err
	}
	var out []store.DriftChange
	seen := map[store.DriftChange]bool{}
	for _, ch := range cs {
		m := base
		if ch.Kind == equiv.Added {
			m = lm
		}
		dc := store.DriftChange{Field: ch.Path}
		if id, ok := model.EntityAt(m, ch.Path); ok {
			dc.EntityID = id
			for _, x := range model.MooringIDs(m) {
				if *x.ID == id && (ch.Path == x.Path || strings.HasPrefix(ch.Path, x.Path+"/")) {
					dc.Field = strings.TrimPrefix(strings.TrimPrefix(ch.Path, x.Path), "/")
					break
				}
			}
		}
		if !seen[dc] {
			seen[dc] = true
			out = append(out, dc)
		}
	}
	return out, nil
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
func (w *Watcher) Changed(ctx context.Context, _ filewatch.Stat) { w.run(ctx) }

// Rearmed checks the file again after the watch was re-established.
func (w *Watcher) Rearmed(ctx context.Context) { w.run(ctx) }

func (w *Watcher) run(ctx context.Context) {
	if w.C.Pipeline.Deploying() {
		return
	}
	_, err := w.C.Check(ctx)
	w.mu.Lock()
	defer w.mu.Unlock()
	if err == nil {
		w.lastErr = ""
		return
	}
	if msg := err.Error(); msg != w.lastErr && w.C.Log != nil { // log a repeating failure once
		w.lastErr = msg
		w.C.Log.Warn("drift check failed", "err", err)
	}
}

// HookDeployEnd registers the deploy-end hook: CheckAfter with reason
// "deployment" when a deployment ends. Call it before the server serves;
// Pipeline.OnDeployEnd is not safe to call concurrently with Deploy.
func (c *Checker) HookDeployEnd(ctx context.Context) {
	c.Pipeline.OnDeployEnd(func() {
		if !c.Pipeline.Deploying() {
			c.CheckAfter(ctx, ReasonDeployment)
		}
	})
}

// Start runs one Check, then filewatch.Run on dir/file until ctx ends.
func Start(ctx context.Context, c *Checker, dir, file string, opt filewatch.Options) error {
	if c.Path == "" {
		c.Path = filepath.Join(dir, file)
	}
	w := &Watcher{C: c}
	w.run(ctx)
	return filewatch.Run(ctx, dir, file, w, opt)
}
