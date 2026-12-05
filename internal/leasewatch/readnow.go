package leasewatch

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

const readNowWait = 10 * time.Second

// ServeReadNow answers one JSON line {"op":"read-now"} per connection with
// the result of an immediate read, as one JSON line. Peers must run as our
// UID or in our GID. It returns nil when l is closed or ctx ends.
func ServeReadNow(ctx context.Context, l net.Listener, reqs chan<- ReadNowRequest) error {
	go func() { <-ctx.Done(); l.Close() }()
	for {
		c, err := l.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		go serveReadNowConn(ctx, c, reqs)
	}
}

func serveReadNowConn(ctx context.Context, c net.Conn, reqs chan<- ReadNowRequest) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(readNowWait + 5*time.Second))
	answer := func(v any) { _ = json.NewEncoder(c).Encode(v) }
	type errAns struct {
		Error string `json:"error"`
	}
	if !helperproto.PeerAllowed(c, uint32(os.Getuid()), uint32(os.Getgid())) {
		answer(errAns{"peer not allowed"})
		return
	}
	line, err := bufio.NewReaderSize(c, 4096).ReadSlice('\n')
	var req struct {
		Op string `json:"op"`
	}
	if err != nil || json.Unmarshal(line, &req) != nil || req.Op != "read-now" {
		answer(errAns{"unknown op"})
		return
	}
	reply := make(chan ReadNowResult, 1)
	timeout := time.NewTimer(readNowWait)
	defer timeout.Stop()
	select {
	case reqs <- ReadNowRequest{Reply: reply}:
	case <-timeout.C:
		answer(errAns{"watcher busy"})
		return
	case <-ctx.Done():
		return
	}
	select {
	case r := <-reply:
		answer(r)
	case <-timeout.C:
		answer(errAns{"timed out"})
	case <-ctx.Done():
	}
}
