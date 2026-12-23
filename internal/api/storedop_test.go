package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/store"
)

// storedOps are the draft's stored operations.
func storedOps(t *testing.T, f *fixture) []store.Op {
	t.Helper()
	ops, ok, err := f.audit.DraftOps(context.Background())
	if err != nil || !ok {
		t.Fatalf("DraftOps: replayable %v, %v", ok, err)
	}
	return ops
}

func opBody(t *testing.T, o store.Op) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(o.Body, &m); err != nil {
		t.Fatalf("body %q: %v", o.Body, err)
	}
	return m
}

func TestStoredOpCreateGetsAssignedID(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	before := len(storedOps(t, f))
	code, b := f.write(t, "POST", "/v1/pools", tag, `{"subnet":"`+idOf(t, f, "subnet:10.0.1.0_24")+`","ranges":[{"low":"10.0.1.5","high":"10.0.1.9"}]}`)
	if code != 201 {
		t.Fatalf("post: %d %v", code, b)
	}
	ops := storedOps(t, f)
	if len(ops) != before+1 {
		t.Fatalf("ops %d, want %d", len(ops), before+1)
	}
	o := ops[before]
	if o.Method != "POST" || o.Path != "/v1/pools" || opBody(t, o)["id"] != b["id"] || b["id"] == nil {
		t.Errorf("op %+v, answer id %v", o, b["id"])
	}
}

func TestStoredOpKeySecretVerbatim(t *testing.T) {
	f, tag := keyFixture(t)
	before := len(storedOps(t, f))
	w := f.do("POST", "/v1/keys", f.authHdr(), `{"name":"k2","algorithm":"hmac-sha512","secret":"`+fakeSecretA+`"}`, "If-Match", tag)
	if w.Code != 201 {
		t.Fatalf("post: %d %s", w.Code, w.Body)
	}
	ops := storedOps(t, f)
	if len(ops) != before+1 || opBody(t, ops[before])["secret"] != fakeSecretA {
		t.Fatalf("ops %+v", ops)
	}
	if g := f.do("GET", "/v1/draft", f.authHdr(), ""); strings.Contains(g.Body.String(), fakeSecretA) {
		t.Error("GET /v1/draft shows the secret")
	}
	f.audit.mu.Lock()
	defer f.audit.mu.Unlock()
	for _, e := range f.audit.entries {
		if strings.Contains(toJSON(t, e), fakeSecretA) {
			t.Errorf("audit entry shows the secret: %+v", e.Path)
		}
	}
	if strings.Contains(f.logs.String(), fakeSecretA) {
		t.Error("log shows the secret")
	}
}

func TestStoredOpDeleteNoBody(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	before := len(storedOps(t, f))
	if w := f.do("DELETE", f.at(t, "/v1/pools/{pool:10.0.0.0_24/10.0.0.200-10.0.0.210}"), f.authHdr(), "", "If-Match", tag); w.Code != 200 && w.Code != 204 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	ops := storedOps(t, f)
	if len(ops) != before+1 || ops[before].Method != "DELETE" || len(ops[before].Body) != 0 {
		t.Errorf("ops %+v", ops)
	}
}

func TestStoredOpsBatch(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	before := len(storedOps(t, f))
	sub := idOf(t, f, "subnet:10.0.1.0_24")
	req := `{"operations":[
	{"method":"POST","path":"/v1/pools","body":{"subnet":"` + sub + `","ranges":[{"low":"10.0.1.5","high":"10.0.1.9"}]}},
	{"method":"POST","path":"/v1/reservations","body":{"name":"bx1","mac":"02:00:00:00:00:b1"}},
	{"method":"PUT","path":"/v1/global/options/domain-name-servers","body":{"value":"192.168.10.11"}}]}`
	w := f.do("POST", "/v1/draft/batch", f.authHdr(), req, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("batch: %d %s", w.Code, w.Body)
	}
	ops := storedOps(t, f)
	if len(ops) != before+3 {
		t.Fatalf("ops %+v", ops)
	}
	ops = ops[before:]
	if ops[0].Method != "POST" || ops[0].Path != "/v1/pools" || opBody(t, ops[0])["id"] == nil ||
		ops[1].Path != "/v1/reservations" || opBody(t, ops[1])["id"] == nil ||
		ops[2].Method != "PUT" || ops[2].Path != "/v1/global/options/domain-name-servers" || opBody(t, ops[2])["value"] != "192.168.10.11" {
		t.Errorf("ops %+v", ops)
	}
}

func TestStoredOpProfilePut(t *testing.T) {
	f, tag := ns10Fixture(t)
	before := len(storedOps(t, f))
	if code, _, body := f.jsonOf(t, "PUT", f.at(t, "/v1/profile/subnets/{subnet:192.168.30.0_24}"), r30, tag); code != 200 {
		t.Fatalf("PUT: %d %s", code, body)
	}
	ops := storedOps(t, f)
	if len(ops) != before+1 || ops[before].Method != "PUT" || ops[before].Path != "/v1/profile/subnets/"+idOf(t, f, "subnet:192.168.30.0_24") || string(ops[before].Body) != r30 {
		t.Errorf("ops %+v", ops)
	}
}

func TestStoredOpRefusedWriteNotStored(t *testing.T) {
	f, tag := subnetFixture(t, poolSrc)
	before := storedOps(t, f)
	if code, b := f.write(t, "POST", "/v1/pools", tag, `{"subnet":"`+idOf(t, f, "subnet:10.0.1.0_24")+`","ranges":[{"low":"10.9.9.5","high":"10.9.9.9"}]}`); code < 400 {
		t.Fatalf("not refused: %d %v", code, b)
	}
	if after := storedOps(t, f); len(after) != len(before) {
		t.Errorf("ops %+v -> %+v", before, after)
	}
}

func TestStoredOpDryRunNotStored(t *testing.T) {
	d := newDepFixture(t)
	before := len(storedOps(t, d.fixture))
	if code, _, raw, _ := d.dry(dryOps, d.tag); code != 200 {
		t.Fatalf("dry: %d %s", code, raw)
	}
	if after := len(storedOps(t, d.fixture)); after != before {
		t.Errorf("ops %d -> %d", before, after)
	}
}
