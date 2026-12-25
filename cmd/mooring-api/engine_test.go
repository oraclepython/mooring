package main

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/durable"
	"github.com/oraclepython/mooring/internal/store"
)

// leftWorkflow serves once on dir and leaves a workflow of another version there.
func leftWorkflow(t *testing.T, dir string) {
	t.Helper()
	serveLogDir(t, dir)
	ctx := context.Background()
	st, err := store.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ready := make(chan struct{})
	close(ready)
	r, err := durable.Start(ctx, durable.Config{DB: st.DB(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Abandoned: func(context.Context, store.SQLTx, string) error { return nil },
		Follow: map[string]durable.Follow{durable.KindChangeSet: {Ready: ready,
			Wait:  func(c context.Context, _ string) error { <-c.Done(); return c.Err() },
			Close: func(context.Context, store.SQLTx, string) error { return nil }}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Begin(durable.KindChangeSet, "left", func(context.Context, store.SQLTx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(ctx, "UPDATE workflow_status SET application_version = '0' WHERE workflow_uuid = 'left'"); err != nil {
		t.Fatal(err)
	}
}

// startServe serves dir until stop, which fails the test if the stop is slow.
func startServe(t *testing.T, dir string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := &syncBuffer{}
	done := make(chan error, 1)
	env := func(k string) string {
		if k == "MOORING_DATA" {
			return dir
		}
		return ""
	}
	go func() { done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0"}, env, out, io.Discard) }()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(out.String(), `"listening"`); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("no listen line: %s", out.String())
		}
	}
	return func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the stop is held up")
		}
	}
}

func setEngineCheckAfter(t *testing.T, d time.Duration) {
	old := engineCheckAfter
	engineCheckAfter = d
	t.Cleanup(func() { engineCheckAfter = old })
}

func TestServeChecksEngine(t *testing.T) {
	dir := t.TempDir()
	leftWorkflow(t, dir)
	setEngineCheckAfter(t, 10*time.Millisecond)
	stop := startServe(t, dir)
	defer stop()
	st, err := store.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		n, ok, err := st.NotificationLatest(context.Background(), "engine-leftovers")
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			if !strings.Contains(string(n.Detail), `"other_version"`) {
				t.Errorf("detail %s", n.Detail)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("no notification: the check did not run")
		}
	}
}

func TestStopDuringEngineWait(t *testing.T) {
	setEngineCheckAfter(t, time.Hour)
	startServe(t, t.TempDir())()
}
