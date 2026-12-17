package filewatch

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// Handler is told when the watched file settled after a change, or when the
// watch was lost and re-armed (state unknown: re-check). Rearmed returns true
// when its work succeeded; false clears the remembered stat so the next poll
// tick calls Changed. Changed returns true
// when the change was handled; false asks for a retry: the next poll tick
// (with SafetyPoll off: the next event) calls Changed again.
type Handler interface {
	Changed(ctx context.Context, st Stat) bool
	Rearmed(ctx context.Context) bool
}

// Options: zero Debounce = 2s; SafetyPoll 0 = off.
type Options struct {
	Debounce   time.Duration
	SafetyPoll time.Duration
	Log        *slog.Logger
	// Reset carries a new SafetyPoll; 0 turns the poll off; nil: never changes.
	Reset <-chan time.Duration
	// OnStart, if set, is called once by Run after the watch is armed and the
	// initial stat was captured, before the event loop. It returns false when
	// its work failed: last is then cleared so the next safety-poll tick calls
	// Changed (a retry); with the poll off there is no retry.
	OnStart func(ctx context.Context) bool
}

// Run watches dir/file until ctx ends (returns nil) or the watch cannot be
// set up (returns the error). Handler calls are made from one goroutine, never
// concurrently.
func Run(ctx context.Context, dir, file string, h Handler, opt Options) error {
	evs, err := Watch(ctx, dir, file, opt.Log)
	if err != nil {
		return err
	}
	return run(ctx, filepath.Join(dir, file), evs, h, opt)
}

func run(ctx context.Context, path string, evs <-chan Event, h Handler, opt Options) error {
	if opt.Debounce <= 0 {
		opt.Debounce = 2 * time.Second
	}
	log := opt.Log
	if log == nil {
		log = slog.Default()
	}
	var last Stat
	if fi, err := os.Stat(path); err == nil {
		last = StatOf(fi)
	}
	if opt.OnStart != nil && !opt.OnStart(ctx) {
		last = Stat{}
	}
	var poll <-chan time.Time
	var tick *time.Ticker
	defer func() {
		if tick != nil {
			tick.Stop()
		}
	}()
	setPoll := func(d time.Duration) {
		if tick != nil {
			tick.Stop()
			tick, poll = nil, nil
		}
		if d > 0 {
			tick = time.NewTicker(d)
			poll = tick.C
		}
	}
	setPoll(opt.SafetyPoll)
	timer := time.NewTimer(time.Hour)
	if !timer.Stop() {
		<-timer.C
	}
	defer timer.Stop()
	pending, rearm, warned := false, false, false
	for {
		select {
		case <-ctx.Done():
			return nil
		case e, ok := <-evs:
			if !ok {
				return nil
			}
			if e.Rearm {
				rearm = true
			}
			if pending && !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			pending = true
			timer.Reset(opt.Debounce)
		case <-timer.C:
			pending = false
			if rearm {
				rearm = false
				fi, serr := os.Stat(path) // before Rearmed: a change during it is seen later
				if h.Rearmed(ctx) && serr == nil {
					last = StatOf(fi)
				} else {
					last = Stat{}
				}
				continue
			}
			fi, err := os.Stat(path)
			if err != nil {
				if !warned {
					warned = true
					log.Warn("file watch: stat failed", "path", path, "err", err)
				}
				continue
			}
			if st := StatOf(fi); h.Changed(ctx, st) {
				last = st
			}
		case d := <-opt.Reset:
			setPoll(d)
		case <-poll:
			fi, err := os.Stat(path)
			if err != nil {
				continue
			}
			if st := StatOf(fi); st != last {
				if h.Changed(ctx, st) {
					last = st
				}
			}
		}
	}
}
