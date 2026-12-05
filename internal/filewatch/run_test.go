package filewatch

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type rec struct {
	mu      sync.Mutex
	changed int
	rearmed int
}

func (r *rec) Changed(context.Context, Stat) { r.mu.Lock(); r.changed++; r.mu.Unlock() }
func (r *rec) Rearmed(context.Context)       { r.mu.Lock(); r.rearmed++; r.mu.Unlock() }
func (r *rec) get() (int, int)               { r.mu.Lock(); defer r.mu.Unlock(); return r.changed, r.rearmed }

func start(t *testing.T, content string, evs <-chan Event, opt Options) (*rec, string, func()) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f")
	if content != "" {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := &rec{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, path, evs, r, opt) }()
	return r, path, func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run returned %v", err)
		}
	}
}

func TestRunDebounceCoalesces(t *testing.T) {
	evs := make(chan Event)
	r, _, stop := start(t, "a", evs, Options{Debounce: 50 * time.Millisecond})
	defer stop()
	for range 5 {
		evs <- Event{}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if c, a := r.get(); c != 1 || a != 0 {
		t.Fatalf("changed=%d rearmed=%d", c, a)
	}
}

func TestRunRearm(t *testing.T) {
	evs := make(chan Event)
	r, _, stop := start(t, "a", evs, Options{Debounce: 50 * time.Millisecond})
	defer stop()
	evs <- Event{}
	evs <- Event{Rearm: true}
	time.Sleep(200 * time.Millisecond)
	if c, a := r.get(); c != 0 || a != 1 {
		t.Fatalf("changed=%d rearmed=%d", c, a)
	}
}

func TestRunSafetyPollOff(t *testing.T) {
	evs := make(chan Event)
	r, path, stop := start(t, "a", evs, Options{Debounce: 20 * time.Millisecond})
	defer stop()
	os.WriteFile(path, []byte("longer"), 0o644)
	time.Sleep(200 * time.Millisecond)
	if c, a := r.get(); c != 0 || a != 0 {
		t.Fatalf("changed=%d rearmed=%d", c, a)
	}
}

func TestRunSafetyPollCatchesChange(t *testing.T) {
	evs := make(chan Event)
	r, path, stop := start(t, "a", evs, Options{SafetyPoll: 30 * time.Millisecond})
	defer stop()
	time.Sleep(20 * time.Millisecond) // let run take its initial stat
	os.WriteFile(path, []byte("longer content"), 0o644)
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if c, _ := r.get(); c == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if c, _ := r.get(); c != 1 {
		t.Fatalf("changed=%d, want 1", c)
	}
	time.Sleep(150 * time.Millisecond)
	if c, _ := r.get(); c != 1 {
		t.Fatalf("changed=%d after quiet period, want 1", c)
	}
}

func TestRunStatMissing(t *testing.T) {
	evs := make(chan Event)
	r, _, stop := start(t, "", evs, Options{Debounce: 20 * time.Millisecond})
	defer stop()
	evs <- Event{}
	time.Sleep(100 * time.Millisecond)
	if c, a := r.get(); c != 0 || a != 0 {
		t.Fatalf("changed=%d rearmed=%d", c, a)
	}
}

func TestRunWatchFails(t *testing.T) {
	err := Run(context.Background(), filepath.Join(t.TempDir(), "nope"), "f", &rec{}, Options{})
	if err == nil {
		t.Fatal("want error for a missing dir")
	}
}

func TestRunReturnsNilOnCancel(t *testing.T) {
	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, dir, "f", &rec{}, Options{}) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return")
	}
}
