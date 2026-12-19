package dhcpevent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// requestTimeout is how long a connection may take to send its request line;
// a var so tests can shorten it.
var requestTimeout = 5 * time.Second

// overCapWait is how long a connection beyond maxEventConns may take to send a health op (leg 21).
var overCapWait = time.Second

const (
	maxEventConns   = 8
	maxSubRequest   = 1024
	writeTimeout    = 10 * time.Second
	defaultHeartbit = 15 * time.Second
)

// Server serves the helper's events socket: a subscriber sends one
// {"op":"subscribe","after":N} line and receives the spool's events after N,
// then live ones, as JSON lines, with heartbeats while idle. A missing
// "after" is 0. Whenever the next event's seq is not last+1 (retention
// dropped events, or the spool was reset) a stored-nowhere gap event
// (seq 0) precedes it. An optional "epoch" in the request asks for a hello
// line first (leg 20) and resets the subscriber when the spool's epoch differs.
type Server struct {
	Spool     *Spool
	Lines     *LogRing // nil: op "log" is refused
	PeerUID   int
	PeerGID   int
	Log       *slog.Logger
	Heartbeat time.Duration // 15 s when 0
	Now       func() time.Time
	Health    func() Health // nil: never stuck (leg 20)

	hook func(point string) // tests: "read" before each spool read, "wait" before parking
}

type subRequest struct {
	Op    string  `json:"op"`
	After uint64  `json:"after"`
	Epoch *string `json:"epoch,omitempty"`
}

// health is the follower's health plus the spool's epoch and last seq.
func (s *Server) health() Health {
	var h Health
	if s.Health != nil {
		h = s.Health()
	}
	h.Epoch, h.Last = s.Spool.Epoch(), s.Spool.Last()
	return h
}

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) logger() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func (s *Server) heartbeat() time.Duration {
	if s.Heartbeat > 0 {
		return s.Heartbeat
	}
	return defaultHeartbit
}

// Serve accepts connections on l until l is closed (then it ends every
// connection and returns nil).
func (s *Server) Serve(l net.Listener) error {
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		open = map[net.Conn]struct{}{}
		done = make(chan struct{})
	)
	defer func() {
		close(done)
		mu.Lock()
		for c := range open {
			c.Close()
		}
		mu.Unlock()
		wg.Wait()
	}()
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			return err
		}
		if !helperproto.PeerAllowed(c, uint32(s.PeerUID), uint32(s.PeerGID)) {
			s.logger().Warn("events peer refused")
			c.Close()
			continue
		}
		mu.Lock()
		if len(open) >= maxEventConns {
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer c.Close()
				s.overCap(c)
			}()
			continue
		}
		open[c] = struct{}{}
		mu.Unlock()
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				delete(open, c)
				mu.Unlock()
				c.Close()
			}()
			s.serveConn(c, done)
		}()
	}
}

// overCap answers a connection beyond maxEventConns: a health op still gets
// its answer, so the healthcheck holds under load (leg 21); anything else, or
// nothing within overCapWait, gets busy.
func (s *Server) overCap(c net.Conn) {
	c.SetReadDeadline(time.Now().Add(overCapWait))
	line, err := bufio.NewReaderSize(c, maxSubRequest).ReadSlice('\n')
	if err == nil {
		var req subRequest
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if dec.Decode(&req) == nil && req.Op == "health" {
			writeLine(c, map[string]any{"health": s.health()})
			return
		}
	}
	c.SetWriteDeadline(time.Now().Add(writeTimeout))
	c.Write([]byte("{\"error\":\"busy\"}\n"))
}

func writeLine(c net.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.SetWriteDeadline(time.Now().Add(writeTimeout))
	_, err = c.Write(append(b, '\n'))
	return err
}

func badRequest(c net.Conn, reason string) {
	writeLine(c, map[string]string{"error": "bad request: " + reason})
}

func (s *Server) serveConn(c net.Conn, done <-chan struct{}) {
	c.SetReadDeadline(time.Now().Add(requestTimeout))
	br := bufio.NewReaderSize(c, maxSubRequest)
	line, err := br.ReadSlice('\n')
	if err != nil {
		switch {
		case errors.Is(err, io.EOF) && len(line) == 0:
			// closed before any byte: a health check; silent
		case errors.Is(err, bufio.ErrBufferFull):
			badRequest(c, "request longer than 1 KiB")
		case errors.Is(err, io.EOF):
			badRequest(c, "request is not one line")
		default:
			badRequest(c, "no request within 5 s")
		}
		return
	}
	var req subRequest
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		badRequest(c, err.Error())
		return
	}
	if len(bytes.TrimSpace(line[dec.InputOffset():])) != 0 {
		badRequest(c, "trailing data")
		return
	}
	if req.Op != "subscribe" && req.Op != "log" && req.Op != "health" {
		badRequest(c, "unknown op")
		return
	}
	if req.Op == "health" {
		writeLine(c, map[string]any{"health": s.health()})
		return
	}
	if req.Op == "log" && s.Lines == nil {
		badRequest(c, "log not available")
		return
	}
	c.SetReadDeadline(time.Time{})

	// gone is closed when the client closes its side or has sent 1 MiB more.
	gone := make(chan struct{})
	go func() {
		io.Copy(io.Discard, io.LimitReader(br, 1<<20))
		close(gone)
	}()

	if req.Op == "log" {
		err = s.streamLog(c, done, gone)
	} else {
		err = s.stream(c, req.After, req.Epoch, done, gone)
	}
	if err != nil {
		select {
		case <-done:
		default:
			lvl := slog.LevelWarn
			if errors.Is(err, errClientGone) {
				lvl = slog.LevelInfo
			}
			s.logger().Log(context.Background(), lvl, "events subscriber dropped", "error", err.Error())
		}
	}
}

var errClientGone = errors.New("client gone")

// gap builds a gap event that is not stored (seq 0).
func (s *Server) gap(after uint64, reason string, first uint64, end time.Time) Event {
	now := s.now().UTC()
	detail, _ := json.Marshal(map[string]any{
		"start": nil, "end": end, "reason": reason, "after": after, "first_seq": first,
	})
	return Event{
		ID:     ID(now, "gap "+reason+" "+strconv.FormatUint(after, 10)),
		Type:   Gap,
		Time:   now,
		Source: SourcePublisher,
		Detail: detail,
	}
}

func (s *Server) hooked(point string) {
	if s.hook != nil {
		s.hook(point)
	}
}

func (s *Server) stream(c net.Conn, after uint64, epoch *string, done, gone <-chan struct{}) error {
	sp := s.Spool
	last := after
	if epoch != nil {
		if err := writeLine(c, map[string]any{"hello": s.health()}); err != nil {
			return err
		}
	}
	reset := after > sp.Last() || (epoch != nil && *epoch != "" && *epoch != sp.Epoch())
	if reset {
		// The spool was reset (a newer subscriber state, or another spool's
		// epoch): tell it, then replay what there is.
		first := sp.Oldest()
		if first == 0 {
			first = sp.Last() + 1
		}
		end := s.now().UTC() // an empty spool: now
		sp.After(first-1, func(e Event) bool { end = e.Time; return false })
		if err := writeLine(c, s.gap(after, "spool-reset", first, end)); err != nil {
			return err
		}
		last = first - 1
	}
	hb := s.heartbeat()
	for {
		wake := sp.Notify() // before reading, so no append slips by
		s.hooked("read")
		var werr error
		err := sp.After(last, func(e Event) bool {
			if e.Seq <= last {
				return true
			}
			if e.Seq != last+1 {
				// Retention dropped last+1..e.Seq-1 before we read them.
				if werr = writeLine(c, s.gap(last, "spool-overflow", e.Seq, e.Time)); werr != nil {
					return false
				}
			}
			if werr = writeLine(c, e); werr != nil {
				return false
			}
			last = e.Seq
			return true
		})
		if werr != nil {
			return werr
		}
		if err != nil {
			return err
		}
		t := time.NewTimer(hb)
		s.hooked("wait")
		select {
		case <-wake:
			t.Stop()
		case <-t.C:
			hbLine := map[string]any{"heartbeat": s.now().UTC().Format(time.RFC3339Nano), "last": last}
			if h := s.health(); h.Stuck {
				hbLine["stuck"], hbLine["problem"] = true, h.Problem
			} else {
				hbLine["stuck"] = false
			}
			if err := writeLine(c, hbLine); err != nil {
				return err
			}
		case <-done:
			t.Stop()
			return nil
		case <-gone:
			t.Stop()
			return errClientGone
		}
	}
}

// streamLog sends the ring's lines, then every new one, with heartbeats while
// idle. Lines are a live view: a reader that fell behind the ring gets a gap.
func (s *Server) streamLog(c net.Conn, done, gone <-chan struct{}) error {
	var n uint64
	hb := s.heartbeat()
	for {
		wake := s.Lines.Notify() // before reading, so no add slips by
		s.hooked("read")
		lines, next := s.Lines.Since(n)
		if n != 0 && next-n > uint64(len(lines)) {
			lost := next - n - uint64(len(lines))
			if err := writeLine(c, map[string]any{"gap": "log-overflow", "lost": lost}); err != nil {
				return err
			}
		}
		for _, l := range lines {
			if err := writeLine(c, l); err != nil {
				return err
			}
		}
		n = next
		t := time.NewTimer(hb)
		select {
		case <-wake:
			t.Stop()
		case <-t.C:
			if err := writeLine(c, map[string]any{"heartbeat": s.now().UTC().Format(time.RFC3339Nano)}); err != nil {
				return err
			}
		case <-done:
			t.Stop()
			return nil
		case <-gone:
			t.Stop()
			return errClientGone
		}
	}
}
