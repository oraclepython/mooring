package api

import (
	"fmt"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpevent"
	"github.com/oraclepython/mooring/internal/logsub"
)

func TestLogNoSource(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterDhcpEvents()
	m := body(t, f.do("GET", "/v1/log", f.authHdr(), ""), 503)
	if errCode(m) != "helper_unavailable" {
		t.Errorf("%v", m)
	}
}

func TestLogPaging(t *testing.T) {
	f := newFixture(t, 0)
	f.srv.RegisterDhcpEvents()
	sub := &logsub.Subscriber{}
	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i := 1; i <= 5; i++ {
		sub.Feed(dhcpevent.LogLine{Time: t0.Add(time.Duration(i) * time.Second), Line: fmt.Sprintf("l%d", i)})
	}
	f.srv.SetLogSource(sub)
	get := func(q string) map[string]any { return body(t, f.do("GET", "/v1/log"+q, f.authHdr(), ""), 200) }
	names := func(m map[string]any) string {
		s := ""
		for _, x := range m["lines"].([]any) {
			s += x.(map[string]any)["line"].(string) + " "
		}
		return s
	}
	m := get("?limit=2")
	pg := m["page"].(map[string]any)
	base := m["lines"].([]any)[0].(map[string]any)["seq"].(float64) - 5 // seq is clock-seeded
	sq := func(n int) float64 { return base + float64(n) }
	if names(m) != "l5 l4 " || pg["total"] != float64(5) || pg["limit"] != float64(2) || pg["next"] != sq(4) {
		t.Fatalf("%v", m)
	}
	m = get(fmt.Sprintf("?limit=2&before=%d", int64(sq(4))))
	if names(m) != "l3 l2 " || m["page"].(map[string]any)["next"] != sq(2) {
		t.Fatalf("%v", m)
	}
	m = get(fmt.Sprintf("?limit=2&before=%d", int64(sq(2))))
	if names(m) != "l1 " {
		t.Fatalf("%v", m)
	}
	if _, ok := m["page"].(map[string]any)["next"]; ok {
		t.Errorf("next present: %v", m)
	}
	if e := body(t, f.do("GET", "/v1/log?limit=0", f.authHdr(), ""), 400); errCode(e) != "invalid_range" {
		t.Errorf("%v", e)
	}
	if e := body(t, f.do("GET", "/v1/log?limit=501", f.authHdr(), ""), 400); errCode(e) != "invalid_range" {
		t.Errorf("%v", e)
	}
	if e := body(t, f.do("GET", "/v1/log?before=x", f.authHdr(), ""), 400); errCode(e) != "invalid_value" {
		t.Errorf("%v", e)
	}
}
