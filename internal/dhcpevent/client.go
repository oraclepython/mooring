package dhcpevent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"
)

// clientIdle is how long Subscribe tolerates silence: 3 heartbeats.
// A package var so tests can shorten it.
var clientIdle = 45 * time.Second

// connectGrace is how long SubscribeNotify waits for a first server line
// before it counts the connection as up. A package var so tests can shorten it.
var connectGrace = time.Second

const maxEventLine = 1 << 20

// Subscribe connects to the events socket, asks for events after `after`,
// and calls fn for each event (heartbeats are not passed on) until ctx is
// done (returns ctx.Err()), fn returns an error (returned), the server sends
// {"error":…} (returned as an error), or the connection ends or stays silent
// for 3 × heartbeat (45 s) (returned as an error). Events are decoded
// strictly; a line over 1 MiB is an error.
func Subscribe(ctx context.Context, socket string, after uint64, fn func(Event) error) error {
	return SubscribeNotify(ctx, socket, after, nil, fn)
}

// SubscribeNotify is Subscribe, and calls connected (when not nil) once the
// subscribe line has been written without error.
func SubscribeNotify(ctx context.Context, socket string, after uint64, connected func(), fn func(Event) error) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()

	err = subscribe(c, after, connected, fn)
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return err
}

func subscribe(c net.Conn, after uint64, connected func(), fn func(Event) error) error {
	req, _ := json.Marshal(subRequest{Op: "subscribe", After: after})
	c.SetWriteDeadline(time.Now().Add(writeTimeout))
	// A write error is held back: a server that refuses (busy) closes
	// without reading, and its answer is still worth reading.
	_, werr := c.Write(append(req, '\n'))
	br := bufio.NewReader(c)
	// connected fires on the first non-error line, or after connectGrace
	// of silence on an open connection; a refusal ({"error":…}) never
	// counts as connected.
	pending := werr == nil && connected != nil
	if pending {
		c.SetReadDeadline(time.Now().Add(connectGrace))
		if _, err := br.Peek(1); errors.Is(err, os.ErrDeadlineExceeded) {
			pending = false
			connected()
		}
	}
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 0, 64<<10), maxEventLine)
	for {
		c.SetReadDeadline(time.Now().Add(clientIdle))
		if !sc.Scan() {
			if werr != nil {
				return werr
			}
			if err := sc.Err(); err != nil {
				return fmt.Errorf("events: %w", err)
			}
			return errors.New("events: connection closed")
		}
		line := sc.Bytes()
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(line, &probe); err != nil {
			return fmt.Errorf("events: invalid line: %w", err)
		}
		if raw, ok := probe["error"]; ok {
			var msg string
			json.Unmarshal(raw, &msg)
			return fmt.Errorf("events: server: %s", msg)
		}
		if pending {
			pending = false
			connected()
		}
		if _, ok := probe["heartbeat"]; ok {
			continue
		}
		var e Event
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&e); err != nil {
			return fmt.Errorf("events: invalid event: %w", err)
		}
		if err := fn(e); err != nil {
			return err
		}
	}
}

// FollowLog connects to the events socket, asks for the dhcpd log stream
// (op "log") and calls fn for each line; connected (when not nil) is called
// once the request has been written. Heartbeats are skipped; an overflow note
// reaches fn as one line saying how many were dropped. It returns a non-nil
// error when the connection ends, stays silent for 3 × heartbeat, fn fails,
// or ctx is done (ctx.Err()).
func FollowLog(ctx context.Context, socket string, connected func(), fn func(LogLine) error) error {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()

	err = followLog(c, connected, fn)
	if cerr := ctx.Err(); cerr != nil {
		return cerr
	}
	return err
}

func followLog(c net.Conn, connected func(), fn func(LogLine) error) error {
	c.SetWriteDeadline(time.Now().Add(writeTimeout))
	if _, err := c.Write([]byte("{\"op\":\"log\"}\n")); err != nil {
		return err
	}
	if connected != nil {
		connected()
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 0, 64<<10), maxEventLine)
	for {
		c.SetReadDeadline(time.Now().Add(clientIdle))
		if !sc.Scan() {
			if err := sc.Err(); err != nil {
				return fmt.Errorf("log: %w", err)
			}
			return errors.New("log: connection closed")
		}
		var m struct {
			Error     string    `json:"error"`
			Heartbeat *string   `json:"heartbeat"`
			Gap       string    `json:"gap"`
			Lost      int       `json:"lost"`
			Time      time.Time `json:"time"`
			Line      string    `json:"line"`
		}
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			return fmt.Errorf("log: invalid line: %w", err)
		}
		switch {
		case m.Error != "":
			return fmt.Errorf("log: server: %s", m.Error)
		case m.Heartbeat != nil:
			continue
		case m.Gap != "":
			err := fn(LogLine{Time: time.Now().UTC(), Line: fmt.Sprintf("(%d log lines were dropped: the reader fell behind)", m.Lost)})
			if err != nil {
				return err
			}
		default:
			if err := fn(LogLine{Time: m.Time, Line: m.Line}); err != nil {
				return err
			}
		}
	}
}
