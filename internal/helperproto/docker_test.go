package helperproto

import (
	"bytes"
	"strings"
	"testing"
)

func TestDemux(t *testing.T) {
	var b bytes.Buffer
	writeFrame(&b, 1, []byte("out1\n"))
	writeFrame(&b, 2, []byte("err1\n"))
	writeFrame(&b, 1, []byte("out2\n"))
	got, err := demux(&b, 1<<10)
	if err != nil || got != "out1\nerr1\nout2\n" {
		t.Fatalf("demux = %q, %v", got, err)
	}

	// A truncated frame is an error, not silently short output.
	b.Reset()
	writeFrame(&b, 2, []byte("abcdef"))
	if _, err := demux(bytes.NewReader(b.Bytes()[:10]), 1<<10); err == nil {
		t.Fatal("truncated frame: no error")
	}

	// Output beyond the cap is dropped and marked, the stream still drained.
	b.Reset()
	writeFrame(&b, 2, []byte(strings.Repeat("x", 100)))
	writeFrame(&b, 2, []byte("tail"))
	got, err = demux(&b, 10)
	if err != nil || !strings.HasPrefix(got, "xxxxxxxxxx") || !strings.Contains(got, "truncated") || strings.Contains(got, "tail") {
		t.Fatalf("capped demux = %q, %v", got, err)
	}
}
