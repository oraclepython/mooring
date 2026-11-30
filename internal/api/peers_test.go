package api

import (
	"net/url"
	"slices"
	"strings"
	"testing"
)

const peerSrc = "failover peer \"dhcp-failover\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tport 647;\n\tpeer address 10.0.0.3;\n\tpeer port 647;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"failover peer \"spare\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"dhcp-failover\";\n\t\trange 10.0.0.10 10.0.0.20;\n\t}\n}\n"

func peerFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := subnetFixture(t, peerSrc)
	f.srv.RegisterFailoverPeers()
	return f, tag
}

func TestPeerListAndGet(t *testing.T) {
	f, _ := peerFixture(t)
	w := f.do("GET", "/v1/failover-peers", f.authHdr(), "")
	list, _ := decodeObject(t, w)["failover_peers"].([]any)
	if w.Code != 200 || len(list) != 2 || w.Header().Get("ETag") == "" {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	w = f.do("GET", "/v1/failover-peers/dhcp-failover", f.authHdr(), "")
	v := decodeObject(t, w)
	if w.Code != 200 || v["name"] != "dhcp-failover" || v["parent"] != "global" || !hasStatement(v, "address 10.0.0.2") || !hasStatement(v, "primary") || !hasStatement(v, "load balance max seconds 3") {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/failover-peers/nope", f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
}

func TestPeerPostPatch(t *testing.T) {
	f, tag := peerFixture(t)
	body := `{"name":"new peer","statements":[{"text":"secondary"},{"text":"address 10.0.0.9"},{"text":"peer address 10.0.0.8"},{"text":"max-response-delay 30"},{"text":"max-unacked-updates 10"}]}`
	w := f.do("POST", "/v1/failover-peers", f.authHdr(), body, "If-Match", tag)
	if w.Code != 201 || w.Header().Get("Location") != "/v1/failover-peers/"+url.PathEscape("new peer") {
		t.Fatalf("post: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
	out := rendered(t, f)
	if !strings.Contains(out, "failover peer \"new peer\"") || !strings.Contains(out, "address 10.0.0.9;") {
		t.Errorf("not rendered:\n%s", out)
	}
	// After the last peer, before the subnet users.
	if i, j := strings.Index(out, "\"spare\""), strings.Index(out, "\"new peer\""); j < i || j > strings.Index(out, "subnet") {
		t.Errorf("placement:\n%s", out)
	}
	tag = f.etagNow(t)
	if w := f.do("POST", "/v1/failover-peers", f.authHdr(), body, "If-Match", tag); w.Code != 409 {
		t.Errorf("duplicate: %d", w.Code)
	}
	for _, bad := range []string{`{}`, `{"name":"x","statements":[{"text":"nonsense 1"}]}`, `{"name":"x","statements":[{"text":"option routers 10.0.0.1"}]}`,
		`{"name":"x","statements":[{"text":"port 647"},{"text":"port 648"}]}`, `{"name":"x","parent":"global"}`, `{"name":"x","statements":[{"text":"port abc"}]}`} {
		if w := f.do("POST", "/v1/failover-peers", f.authHdr(), bad, "If-Match", tag); w.Code != 400 && w.Code != 422 {
			t.Errorf("%s: %d %s", bad, w.Code, w.Body.String())
		}
	}
	// PATCH replaces the statements; the name is read-only.
	w = f.do("PATCH", "/v1/failover-peers/spare", f.authHdr(), `{"statements":[{"text":"primary"},{"text":"address 10.0.0.4"},{"text":"peer address 10.0.0.3"},{"text":"max-response-delay 60"},{"text":"max-unacked-updates 10"},{"text":"mclt 3600"},{"text":"split 128"}]}`, "If-Match", tag)
	if w.Code != 200 || !hasStatement(decodeObject(t, w), "address 10.0.0.4") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	if w := f.do("PATCH", "/v1/failover-peers/spare", f.authHdr(), `{"name":"other"}`, "If-Match", tag); w.Code != 400 {
		t.Errorf("rename: %d", w.Code)
	}
}

func TestPeerDelete(t *testing.T) {
	f, tag := peerFixture(t)
	w := f.do("DELETE", "/v1/failover-peers/dhcp-failover", f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-ref-peer") {
		t.Fatalf("referenced: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	// Pool reference and peer go together in a batch.
	code, _, body := f.batch(t, tag, `[{"method":"DELETE","path":"/v1/subnets/10.0.0.0_24/pools/10.0.0.10-10.0.0.20"},{"method":"DELETE","path":"/v1/failover-peers/dhcp-failover"}]`)
	if code != 200 || strings.Contains(rendered(t, f), "dhcp-failover") {
		t.Fatalf("batch: %d %s\n%s", code, body, rendered(t, f))
	}
	tag = f.etagNow(t)
	if w := f.do("DELETE", "/v1/failover-peers/spare", f.authHdr(), "", "If-Match", tag); w.Code != 200 {
		t.Errorf("unused: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("DELETE", "/v1/failover-peers/spare", f.authHdr(), "", "If-Match", f.etagNow(t)); w.Code != 404 {
		t.Errorf("gone: %d", w.Code)
	}
}

func TestPeerBatchCreate(t *testing.T) {
	f, tag := peerFixture(t)
	peer := `{"name":"n","statements":[{"text":"primary"},{"text":"address 10.0.0.2"},{"text":"peer address 10.0.0.3"},{"text":"max-response-delay 60"},{"text":"max-unacked-updates 10"},{"text":"mclt 3600"},{"text":"split 128"},{"text":"load balance max seconds 3"}]}`
	pool := `{"ranges":[{"low":"10.0.0.50","high":"10.0.0.60"}],"failover_peer":"n"}`
	// The pool first names a peer that is not there yet: L3 judges the final state.
	code, _, body := f.batch(t, tag, `[{"method":"POST","path":"/v1/subnets/10.0.0.0_24/pools","body":`+pool+`},{"method":"POST","path":"/v1/failover-peers","body":`+peer+`}]`)
	out := rendered(t, f)
	if code != 200 || !strings.Contains(out, `failover peer "n";`) {
		t.Fatalf("batch: %d %s\n%s", code, body, out)
	}
}
