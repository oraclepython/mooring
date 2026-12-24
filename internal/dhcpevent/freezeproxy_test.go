package dhcpevent

import (
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// freezeProxy forwards a Unix socket to the Docker socket and can stop one
// stream from delivering, as a hung daemon would: no error, no end.
type freezeProxy struct {
	path string
	ln   net.Listener
	wg   sync.WaitGroup

	mu     sync.Mutex
	conns  map[*proxyConn]bool
	closed bool
}

type proxyConn struct {
	client, daemon net.Conn

	mu     sync.Mutex // also held while writing to client: freeze is final on return
	path   string     // of the latest request, with its query
	at     time.Time  // when that request came
	answer bool       // the daemon has begun to answer it
	frozen bool
}

func (c *proxyConn) close() {
	c.client.Close()
	c.daemon.Close()
}

func startFreezeProxy(t *testing.T, target string) *freezeProxy {
	t.Helper()
	p := &freezeProxy{path: filepath.Join(t.TempDir(), "d.sock"), conns: map[*proxyConn]bool{}}
	ln, err := net.Listen("unix", p.path)
	if err != nil {
		t.Fatal(err)
	}
	p.ln = ln
	t.Cleanup(p.close)
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			daemon, err := net.Dial("unix", target)
			if err != nil {
				client.Close()
				continue
			}
			c := &proxyConn{client: client, daemon: daemon}
			p.mu.Lock()
			if p.closed {
				p.mu.Unlock()
				c.close()
				return
			}
			p.conns[c] = true
			p.wg.Add(2)
			p.mu.Unlock()
			go p.requests(c)
			go p.responses(c)
		}
	}()
	return p
}

// requests copies client to daemon and notes each request line's path. It
// ends the connection when the client does.
func (p *freezeProxy) requests(c *proxyConn) {
	defer p.wg.Done()
	defer func() {
		p.mu.Lock()
		delete(p.conns, c)
		p.mu.Unlock()
		c.close()
	}()
	buf := make([]byte, 32<<10)
	for {
		n, err := c.client.Read(buf)
		if n > 0 {
			// Go's client sends a bodyless request in one write.
			line, _, _ := strings.Cut(string(buf[:n]), "\r\n")
			if f := strings.Fields(line); len(f) == 3 && strings.HasPrefix(f[2], "HTTP/") {
				c.mu.Lock()
				reused := c.frozen
				c.path, c.at, c.answer = f[1], time.Now(), false
				c.mu.Unlock()
				// A new request on a frozen connection is no part of the
				// frozen stream: closing makes the client dial afresh.
				if reused {
					return
				}
			}
			if _, werr := c.daemon.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

// responses copies daemon to client. Once frozen it reads on and drops, so
// that the daemon is not blocked, and leaves the client's side open.
func (p *freezeProxy) responses(c *proxyConn) {
	defer p.wg.Done()
	buf := make([]byte, 32<<10)
	for {
		n, err := c.daemon.Read(buf)
		c.mu.Lock()
		frozen := c.frozen
		c.answer = c.answer || n > 0
		if n > 0 && !frozen {
			if _, werr := c.client.Write(buf[:n]); werr != nil {
				err = werr
			}
		}
		c.mu.Unlock()
		if err != nil {
			if !frozen {
				c.client.Close()
			}
			return
		}
	}
}

// answered says whether a connection is open whose latest request contains
// substr, came after since and is being answered.
func (p *freezeProxy) answered(substr string, since time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		c.mu.Lock()
		ok := !c.frozen && c.answer && c.at.After(since) && strings.Contains(c.path, substr)
		c.mu.Unlock()
		if ok {
			return true
		}
	}
	return false
}

// freeze stops every connection open now whose path contains substr from
// delivering, for good, and returns how many there are.
func (p *freezeProxy) freeze(substr string) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c := range p.conns {
		c.mu.Lock()
		if !c.frozen && strings.Contains(c.path, substr) {
			c.frozen = true
			n++
		}
		c.mu.Unlock()
	}
	return n
}

func (p *freezeProxy) close() {
	p.ln.Close()
	p.mu.Lock()
	p.closed = true
	for c := range p.conns {
		c.close()
	}
	p.mu.Unlock()
	p.wg.Wait()
}
