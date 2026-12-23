package helperproto

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"syscall"
	"testing"
)

// dialClosed connects to a listener that writes answer and closes at once,
// and returns only after that close, so a write on the connection fails.
func dialClosed(t *testing.T, answer []byte) net.Conn {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "h.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	closed := make(chan error, 1)
	go func() {
		s, err := l.Accept()
		if err == nil {
			_, err = s.Write(answer)
			s.Close()
		}
		closed <- err
	}()
	c, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCallReadsRefusalAfterFailedWrite(t *testing.T) {
	line, err := json.Marshal(Response{RC: RCNotRun, Output: "peer uid/gid not allowed"})
	if err != nil {
		t.Fatal(err)
	}
	c := dialClosed(t, append(line, '\n'))
	resp, err := callConn(context.Background(), c, Request{Op: OpRestart})
	if err != nil || resp.OK || resp.RC != RCNotRun || resp.Output != "peer uid/gid not allowed" {
		t.Fatalf("refusal: %+v %v", resp, err)
	}
}

func TestCallWriteErrorWithoutAnswer(t *testing.T) {
	c := dialClosed(t, nil)
	if _, err := callConn(context.Background(), c, Request{Op: OpRestart}); !errors.Is(err, syscall.EPIPE) {
		t.Fatalf("err = %v, want broken pipe", err)
	}
}
