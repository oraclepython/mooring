package api

import (
	"net/http/httptest"
	"testing"
)

func TestParsePage(t *testing.T) {
	for _, tc := range []struct {
		q   string
		bad string
		p   pageReq
	}{
		{"", "", pageReq{}},
		{"limit=0", "limit", pageReq{}},
		{"limit=501", "limit", pageReq{}},
		{"limit=x", "limit", pageReq{}},
		{"offset=-1", "offset", pageReq{}},
		{"limit=2&offset=1", "", pageReq{2, 1, true}},
		{"offset=3", "", pageReq{0, 3, false}},
	} {
		p, err := parsePage(httptest.NewRequest("GET", "/x?"+tc.q, nil))
		if tc.bad != "" {
			if err == nil {
				t.Errorf("%q: no error", tc.q)
			}
			continue
		}
		if err != nil || p != tc.p {
			t.Errorf("%q: %v %v", tc.q, p, err)
		}
	}
}

func TestApplyPage(t *testing.T) {
	l := []int{1, 2, 3, 4}
	w, pg := applyPage(l, pageReq{2, 1, true})
	if len(w) != 2 || w[0] != 2 || pg["total"] != 4 || pg["offset"] != 1 || pg["limit"] != 2 {
		t.Errorf("window %v %v", w, pg)
	}
	w, pg = applyPage(l, pageReq{1, 9, true})
	if w == nil || len(w) != 0 || pg["total"] != 4 {
		t.Errorf("past end %v %v", w, pg)
	}
	w, pg = applyPage(l, pageReq{})
	if len(w) != 4 || pg["limit"] != nil {
		t.Errorf("unlimited %v %v", w, pg)
	}
	w, _ = applyPage([]int(nil), pageReq{})
	if w == nil {
		t.Error("nil window")
	}
}

func TestMatchQAndIPKey(t *testing.T) {
	if !matchQ("", "x") || !matchQ("AB", "xxabxx") || matchQ("zz", "a", "b") || !matchQ("b", "a", "B") {
		t.Error("matchQ")
	}
	if ipKey("10.0.1.0/24").Compare(ipKey("10.0.1.0")) != 0 || ipKey("x").IsValid() || ipKey("10.0.2.0").Compare(ipKey("10.0.10.0")) >= 0 {
		t.Error("ipKey")
	}
}
