package filewatch

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const watchMask = unix.IN_MODIFY | unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_CLOSE_WRITE | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF

// Event is one change notification: Rearm is true after a queue overflow or
// a lost watch (the file's state is unknown; re-read it).
type Event struct{ Rearm bool }

// Watch watches dir with inotify and delivers an event for each change of
// the entry file; a lost watch or a queue overflow is a rearm event. The
// channel is closed when ctx ends.
func Watch(ctx context.Context, dir, file string, log *slog.Logger) (<-chan Event, error) {
	if log == nil {
		log = slog.Default()
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return nil, fmt.Errorf("inotify_init1: %w", err)
	}
	wd, err := unix.InotifyAddWatch(fd, dir, watchMask)
	if err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf("watch %s: %w", dir, err)
	}
	f := os.NewFile(uintptr(fd), "inotify")
	out := make(chan Event, 64)
	send := func(e Event) bool {
		select {
		case out <- e:
			return true
		case <-ctx.Done():
			return false
		}
	}
	go func() {
		<-ctx.Done()
		f.Close() // unblocks the read below
	}()
	go func() {
		defer close(out)
		// rearm re-adds the watch, retrying every second.
		rearm := func() bool {
			unix.InotifyRmWatch(fd, uint32(wd)) // may already be gone
			for {
				w, err := unix.InotifyAddWatch(fd, dir, watchMask)
				if err == nil {
					wd = w
					return true
				}
				log.Warn("file watch: re-adding failed, retrying", "file", file, "dir", dir, "err", err)
				select {
				case <-time.After(time.Second):
				case <-ctx.Done():
					return false
				}
			}
		}
		buf := make([]byte, 64*1024)
		for {
			n, err := f.Read(buf)
			if err != nil {
				return // closed by ctx
			}
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				ev := (*unix.InotifyEvent)(unsafe.Pointer(&buf[off]))
				nameLen := int(ev.Len)
				name := ""
				if nameLen > 0 {
					raw := buf[off+unix.SizeofInotifyEvent : off+unix.SizeofInotifyEvent+nameLen]
					for i, b := range raw {
						if b == 0 {
							raw = raw[:i]
							break
						}
					}
					name = string(raw)
				}
				off += unix.SizeofInotifyEvent + nameLen
				switch {
				case ev.Mask&unix.IN_Q_OVERFLOW != 0:
					if !send(Event{Rearm: true}) {
						return
					}
				case ev.Mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0, ev.Mask&unix.IN_IGNORED != 0 && int(ev.Wd) == wd:
					if !rearm() || !send(Event{Rearm: true}) {
						return
					}
				case name == file:
					if !send(Event{}) {
						return
					}
				}
			}
		}
	}()
	return out, nil
}
