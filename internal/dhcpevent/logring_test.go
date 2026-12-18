package dhcpevent

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

func TestLogRingKeepsLast(t *testing.T) {
	r := &LogRing{Size: 3}
	for i := 1; i <= 5; i++ {
		r.Add(t0, "l"+strconv.Itoa(i))
	}
	ls, next := r.Since(0)
	if next != 5 || len(ls) != 3 || ls[0].Line != "l3" || ls[2].Line != "l5" {
		t.Fatalf("got %v next %d", ls, next)
	}
	ls, next = r.Since(4)
	if next != 5 || len(ls) != 1 || ls[0].Line != "l5" {
		t.Fatalf("got %v next %d", ls, next)
	}
}

func TestLogRingMasks(t *testing.T) {
	r := &LogRing{}
	in := `key x { secret "abc"; }`
	r.Add(t0, in)
	ls, _ := r.Since(0)
	if ls[0].Line != helperproto.Mask(in) || strings.Contains(ls[0].Line, "abc") {
		t.Fatalf("line = %q", ls[0].Line)
	}
}

func TestLogRingCuts(t *testing.T) {
	r := &LogRing{}
	r.Add(t0, strings.Repeat("a", 600))
	ls, _ := r.Since(0)
	if len(ls[0].Line) != 512 {
		t.Fatalf("len = %d", len(ls[0].Line))
	}
}

func TestLogRingNotify(t *testing.T) {
	r := &LogRing{}
	ch := r.Notify()
	select {
	case <-ch:
		t.Fatal("closed early")
	default:
	}
	r.Add(time.Now(), "x")
	select {
	case <-ch:
	default:
		t.Fatal("not closed by Add")
	}
}
