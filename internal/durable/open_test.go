package durable

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

func openNow(t *testing.T, e env) []OpenWorkflow {
	t.Helper()
	open, err := e.r.Open()
	if err != nil {
		t.Fatal(err)
	}
	return open
}

// waiting starts a Runner with one followed operation op1 that waits for release.
func waiting(t *testing.T) (e env, release chan struct{}) {
	t.Helper()
	release = make(chan struct{})
	f := readyFollower()
	f.wait = block(release)
	e = startKinds(t, openDB(t, t.TempDir()), map[string]Follow{KindChangeSet: f.follow()})
	if err := e.r.Begin(KindChangeSet, "op1", insert("op1")); err != nil {
		t.Fatal(err)
	}
	until(t, "Wait", func() bool { return f.waits.Load() == 1 })
	return e, release
}

func TestOpen(t *testing.T) {
	before := time.Now().Add(-time.Second)
	e, release := waiting(t)
	got := openNow(t, e)
	if len(got) != 1 {
		t.Fatalf("open %+v", got)
	}
	w := got[0]
	if w.Started.Before(before) || w.Started.After(time.Now()) || w.Started.Location() != time.UTC {
		t.Errorf("started %v", w.Started)
	}
	w.Started = time.Time{}
	if want := (OpenWorkflow{ID: "op1", Operation: "op1", Kind: KindChangeSet, Status: "PENDING"}); w != want {
		t.Errorf("open %+v", w)
	}
	close(release)
	succeeded(t, e, "op1")
	if got := openNow(t, e); len(got) != 0 {
		t.Errorf("open after the end %+v", got)
	}
}

func TestOpenNothing(t *testing.T) {
	e := start(t)
	if got := openNow(t, e); len(got) != 0 {
		t.Errorf("open %+v", got)
	}
	// A refused save leaves an ended workflow with status ERROR.
	if err := e.r.Do("op1", func(context.Context, store.SQLTx) error { return errors.New("refused") }); err == nil {
		t.Fatal("the save was not refused")
	}
	until(t, "the workflow's error", func() bool { return status(t, e.st.DB(), "op1") == "ERROR" })
	if got := openNow(t, e); len(got) != 0 {
		t.Errorf("open %+v", got)
	}
}

func TestOpenAgain(t *testing.T) {
	release := make(chan struct{})
	f := readyFollower()
	f.wait = func(ctx context.Context, id string) error {
		if id == "op1" && f.waits.Load() == 1 {
			return nil
		}
		return block(release)(ctx, id)
	}
	e := startKinds(t, openDB(t, t.TempDir()), map[string]Follow{KindChangeSet: f.follow()})
	if err := e.r.Begin(KindChangeSet, "op1", insert("op1")); err != nil {
		t.Fatal(err)
	}
	succeeded(t, e, "op1")
	if err := e.r.Again(KindChangeSet, "op1", 2, insert("op1 again")); err != nil {
		t.Fatal(err)
	}
	until(t, "the second Wait", func() bool { return f.waits.Load() == 2 })
	got := openNow(t, e)
	if len(got) != 1 || got[0].ID != "op1.2" || got[0].Operation != "op1" {
		t.Errorf("open %+v", got)
	}
	close(release)
}

func TestOpenChangedRows(t *testing.T) {
	e, release := waiting(t)
	defer close(release)
	exec1(t, e.st.DB(), "UPDATE workflow_status SET application_version = '0' WHERE workflow_uuid = 'op1'")
	if got := openNow(t, e); len(got) != 1 || !got[0].OtherVersion || got[0].NotFollowed {
		t.Errorf("other version: %+v", got)
	}
	for _, s := range []string{"ENQUEUED", "DELAYED", "SUSPENDED", "MAX_RECOVERY_ATTEMPTS_EXCEEDED"} {
		exec1(t, e.st.DB(), "UPDATE workflow_status SET status = ? WHERE workflow_uuid = 'op1'", s)
		if got := openNow(t, e); len(got) != 1 || got[0].Status != s {
			t.Errorf("%s: %+v", s, got)
		}
	}
}

func TestOpenNotFollowed(t *testing.T) {
	e, _ := waiting(t)
	stop(t, e)
	e2 := startKinds(t, e.st, nil)
	got := openNow(t, e2)
	if len(got) != 1 || !got[0].NotFollowed || got[0].OtherVersion || got[0].Kind != KindChangeSet {
		t.Errorf("open %+v", got)
	}
}

func TestOpenOldestFirst(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	f := readyFollower()
	f.wait = block(release)
	e := startKinds(t, openDB(t, t.TempDir()), map[string]Follow{KindChangeSet: f.follow()})
	for _, id := range []string{"a", "c", "b"} {
		if err := e.r.Begin(KindChangeSet, id, insert(id)); err != nil {
			t.Fatal(err)
		}
	}
	// c is the oldest; a and b began at the same moment.
	for id, ms := range map[string]int{"a": 2000, "b": 2000, "c": 1000} {
		exec1(t, e.st.DB(), "UPDATE workflow_status SET created_at = ? WHERE workflow_uuid = ?", ms, id)
	}
	var ids []string
	for _, w := range openNow(t, e) {
		ids = append(ids, w.ID)
	}
	if !slices.Equal(ids, []string{"c", "a", "b"}) {
		t.Errorf("order %v", ids)
	}
}

func TestOpenUnreadable(t *testing.T) {
	e := start(t)
	stop(t, e)
	if err := e.st.Close(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := e.r.Open()
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Error("no error")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Open hangs")
	}
}
