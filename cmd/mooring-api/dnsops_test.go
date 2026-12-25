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

// TestServeEndsDNSOperation: an operation a stopped process left running,
// whose DNS jobs are gone, is ended by a served instance after its start.
func TestServeEndsDNSOperation(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	never := make(chan struct{})
	close(never)
	ops, err := durable.Start(t.Context(), durable.Config{DB: st.DB(), Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Abandoned: func(context.Context, store.SQLTx, string) error { return nil },
		Follow: map[string]durable.Follow{durable.KindHostDNS: {Ready: never,
			Wait:  func(ctx context.Context, _ string) error { <-ctx.Done(); return ctx.Err() },
			Close: func(context.Context, store.SQLTx, string) error { return nil }}}})
	if err != nil {
		t.Fatal(err)
	}
	const id = "0199d000-0000-7000-8000-000000000001"
	err = ops.Begin(durable.KindHostDNS, id, func(ctx context.Context, tx store.SQLTx) error {
		_, err := st.HostTransitionIn(ctx, tx, store.HostTransition{HostID: "host=gone", Since: time.Now(), StaleAt: new(time.Now())},
			store.Operation{ID: id, Subject: "host=gone", CreatedAt: time.Now(),
				Result: []byte(`{"action":"remove","host":"gone","jobs":null}`)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ops.Stop(5 * time.Second); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	out := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"serve", "-listen", "127.0.0.1:0", "-data", dir}, func(string) string { return "" }, out, io.Discard)
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	}()
	deadline := time.Now().Add(20 * time.Second)
	for {
		op, err := st.OperationGet(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if op.Status == store.OperationDone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("operation %s: %s", op.Status, out.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !strings.Contains(out.String(), `"level":"INFO","msg":"dns operations still open","count":1`) {
		t.Errorf("no line about the open operation: %s", out.String())
	}
}
