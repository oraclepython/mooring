package dhcpevent

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestFollowLog(t *testing.T) {
	sock := fakeServer(t, func(c net.Conn) {
		buf := make([]byte, 64)
		n, _ := c.Read(buf)
		if !strings.Contains(string(buf[:n]), `"op":"log"`) {
			t.Errorf("request %q", buf[:n])
		}
		c.Write([]byte(`{"heartbeat":"x"}` + "\n" +
			`{"time":"2026-12-18T10:00:00Z","line":"one"}` + "\n" +
			`{"gap":"log-overflow","lost":7}` + "\n" +
			`{"time":"2026-12-18T10:00:01Z","line":"two"}` + "\n"))
	})
	var got []LogLine
	connected := 0
	err := FollowLog(context.Background(), sock, func() { connected++ }, func(l LogLine) error {
		got = append(got, l)
		return nil
	})
	if err == nil {
		t.Fatal("want an error when the connection ends")
	}
	if connected != 1 || len(got) != 3 {
		t.Fatalf("connected %d, lines %+v", connected, got)
	}
	if got[0].Line != "one" || got[2].Line != "two" || got[2].Time.Second() != 1 {
		t.Errorf("lines %+v", got)
	}
	if got[1].Line != "(7 log lines were dropped: the reader fell behind)" || got[1].Time.IsZero() {
		t.Errorf("gap line %+v", got[1])
	}
}

func TestFollowLogFnError(t *testing.T) {
	sock := fakeServer(t, func(c net.Conn) {
		c.Write([]byte(`{"time":"2026-12-18T10:00:00Z","line":"one"}` + "\n"))
		time.Sleep(time.Second)
	})
	stop := errors.New("stop")
	err := FollowLog(context.Background(), sock, nil, func(LogLine) error { return stop })
	if !errors.Is(err, stop) {
		t.Fatalf("err %v", err)
	}
}
