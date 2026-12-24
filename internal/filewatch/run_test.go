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

func (r *rec) Changed(context.Context, Stat) bool {
	r.mu.Lock()
	r.changed++
	r.mu.Unlock()
	return true
}
func (r *rec) Rearmed(context.Context) bool {
	r.mu.Lock()
	r.rearmed++
	r.mu.Unlock()
	return true
}
func (r *rec) get() (int, int) { r.mu.Lock(); defer r.mu.Unlock(); return r.changed, r.rearmed }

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

// retry returns false on its first call, true afterwards.
type retry struct {
	mu    sync.Mutex
	calls int
}

func (r *retry) Changed(context.Context, Stat) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.calls > 1
}
func (r *retry) Rearmed(context.Context) bool { return true }
func (r *retry) n() int                       { r.mu.Lock(); defer r.mu.Unlock(); return r.calls }

func TestRunRetriesAfterFalse(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("a"), 0o644)
	h := &retry{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- run(ctx, path, make(chan Event), h, Options{SafetyPoll: 30 * time.Millisecond}) }()
	defer func() { cancel(); <-done }()
	time.Sleep(20 * time.Millisecond)
	os.WriteFile(path, []byte("longer content"), 0o644)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) && h.n() < 2 {
		time.Sleep(5 * time.Millisecond)
	}
	if h.n() != 2 {
		t.Fatalf("calls=%d, want 2 (retry after false)", h.n())
	}
	time.Sleep(150 * time.Millisecond)
	if h.n() != 2 {
		t.Fatalf("calls=%d after success, want 2", h.n())
	}
}

func TestRunOnStartAfterWatchArmed(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f")
	os.WriteFile(path, []byte("a"), 0o644)
	r := &rec{}
	starts := 0
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, dir, "f", r, Options{Debounce: 30 * time.Millisecond, OnStart: func(context.Context) bool {
			starts++
			os.WriteFile(path, []byte("edited in OnStart"), 0o644)
			return true
		}})
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, _ := r.get(); c >= 1 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if c, _ := r.get(); c < 1 || starts != 1 {
		t.Fatalf("changed=%d starts=%d", c, starts)
	}
}

func runOnStartPoll(t *testing.T, ok bool, wait func(h *retry)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("a"), 0o644)
	h := &retry{calls: 1} // Changed always returns true
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, path, make(chan Event), h, Options{SafetyPoll: 30 * time.Millisecond,
			OnStart: func(context.Context) bool { return ok }})
	}()
	defer func() { cancel(); <-done }()
	wait(h)
}

func TestRunOnStartFalseRetriesOnPoll(t *testing.T) {
	runOnStartPoll(t, false, func(h *retry) {
		deadline := time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) && h.n() < 2 {
			time.Sleep(5 * time.Millisecond)
		}
		if h.n() != 2 {
			t.Fatalf("Changed calls=%d, want 1", h.n()-1)
		}
		time.Sleep(150 * time.Millisecond)
		if h.n() != 2 {
			t.Fatalf("Changed calls=%d after retry, want 1", h.n()-1)
		}
	})
}

func TestRunOnStartTrueNoChanged(t *testing.T) {
	runOnStartPoll(t, true, func(h *retry) {
		time.Sleep(200 * time.Millisecond)
		if h.n() != 1 {
			t.Fatalf("Changed calls=%d, want 0", h.n()-1)
		}
	})
}

func TestRearmRefreshesLast(t *testing.T) {
	evs := make(chan Event)
	r, path, stop := start(t, "a", evs, Options{Debounce: 20 * time.Millisecond, SafetyPoll: 400 * time.Millisecond}) // far off: the re-arm must come before the first poll
	defer stop()
	time.Sleep(10 * time.Millisecond)
	os.WriteFile(path, []byte("changed content"), 0o644)
	evs <- Event{Rearm: true}
	time.Sleep(1100 * time.Millisecond) // re-arm fires, then two poll ticks
	if c, a := r.get(); c != 0 || a != 1 {
		t.Fatalf("changed=%d rearmed=%d, want 0 and 1", c, a)
	}
}

// failRearm: Rearmed fails; Changed counts calls.
type failRearm struct{ rec }

func (f *failRearm) Rearmed(ctx context.Context) bool { f.rec.Rearmed(ctx); return false }

func TestRearmFailureRetries(t *testing.T) {
	evs := make(chan Event)
	path := filepath.Join(t.TempDir(), "f")
	os.WriteFile(path, []byte("a"), 0o644)
	h := &failRearm{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, path, evs, h, Options{Debounce: 20 * time.Millisecond, SafetyPoll: 40 * time.Millisecond})
	}()
	defer func() { cancel(); <-done }()
	evs <- Event{Rearm: true}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if c, _ := h.get(); c >= 1 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("Changed never called after a failed Rearmed")
}

// TestRunSafetyPollReset: a value on Options.Reset starts, changes or stops
// the safety poll without restarting Run.
func TestRunSafetyPollReset(t *testing.T) {
	evs := make(chan Event)
	reset := make(chan time.Duration, 1)
	r, path, stop := start(t, "a", evs, Options{Debounce: 20 * time.Millisecond, Reset: reset})
	defer stop()
	time.Sleep(20 * time.Millisecond)
	reset <- 20 * time.Millisecond
	time.Sleep(30 * time.Millisecond) // Run takes the new interval
	os.WriteFile(path, []byte("longer content"), 0o644)
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if c, _ := r.get(); c >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	c1, _ := r.get()
	if c1 < 1 {
		t.Fatalf("changed=%d after reset to 20ms, want >=1", c1)
	}
	reset <- 0
	time.Sleep(50 * time.Millisecond)
	os.WriteFile(path, []byte("even longer content here"), 0o644)
	time.Sleep(200 * time.Millisecond)
	if c2, _ := r.get(); c2 != c1 {
		t.Fatalf("changed=%d after poll off, want %d", c2, c1)
	}
}
