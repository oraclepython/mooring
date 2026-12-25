package dnsrec

import (
	"context"
	"errors"
	"testing"
)

// TestRunnerEnded: once per finished job, after its row is gone, and never for
// a failed one.
func TestRunnerEnded(t *testing.T) {
	g := newRig(t, rConf, true)
	var left []int // jobs stored at each call
	g.r.Ended = func() {
		js, err := g.st.DNSJobs(context.Background())
		if err != nil {
			t.Error(err)
		}
		left = append(left, len(js))
	}
	g.runOne(t)
	if len(left) != 1 || left[0] != 0 {
		t.Fatalf("finished job: Ended saw %v", left)
	}
	g.fake.xferErr = errors.New("unreachable")
	g.runOne(t)
	if js, err := g.st.DNSJobs(t.Context()); err != nil || len(js) != 1 {
		t.Fatalf("jobs %+v, %v", js, err)
	}
	if len(left) != 1 {
		t.Fatalf("failed job: Ended saw %v", left)
	}
}
