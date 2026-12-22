package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

const peerSrc = "failover peer \"dhcp-failover\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tport 647;\n\tpeer address 10.0.0.3;\n\tpeer port 647;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"failover peer \"spare\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"dhcp-failover\";\n\t\trange 10.0.0.10 10.0.0.20;\n\t}\n" +
	"\tpool {\n\t\tfailover peer \"spare\";\n\t\trange 10.0.0.30 10.0.0.40;\n\t}\n}\n"

// peerBody is a POST body for a peer named name (JSON-escaped by the caller).
func peerBody(name string) string {
	return `{"name":"` + name + `","statements":[{"text":"secondary"},{"text":"address 10.0.0.9"},{"text":"peer address 10.0.0.8"},{"text":"max-response-delay 30"},{"text":"max-unacked-updates 10"}]}`
}

// peerWithPool is a batch creating peer name (JSON-escaped) and a pool
// naming it in 10.0.0.0/24 at low-high: dhcpd -t refuses a peer no pool
// names (S-peer-unused). The caller resolves it with f.at.
func peerWithPool(name, low, high string) string {
	id := model.NewID(model.KindFailoverPeer)
	return `[{"method":"POST","path":"/v1/failover-peers","body":` + peerBodyID(id, name) + `},` +
		`{"method":"POST","path":"/v1/pools","body":{"subnet":"{subnet:10.0.0.0_24}","ranges":[{"low":"` + low + `","high":"` + high + `"}],"failover_peer":"` + id + `"}}]`
}

// peerBodyID is peerBody with the id the peer is created under.
func peerBodyID(id, name string) string {
	return strings.Replace(peerBody(name), `{"name"`, `{"id":"`+id+`","name"`, 1)
}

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
	w = f.do("GET", f.at(t, "/v1/failover-peers/{failover-peer:dhcp-failover}"), f.authHdr(), "")
	v := decodeObject(t, w)
	if w.Code != 200 || v["name"] != "dhcp-failover" || v["parent"] != "global" || !hasStatement(v, "address 10.0.0.2") || !hasStatement(v, "primary") || !hasStatement(v, "load balance max seconds 3") {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", f.at(t, "/v1/failover-peers/{none:failover-peer}"), f.authHdr(), ""); w.Code != 404 {
		t.Errorf("unknown: %d", w.Code)
	}
}

func TestPeerPostPatch(t *testing.T) {
	f, tag := peerFixture(t)
	body := peerBody("new peer")
	// A peer alone is named by no pool: dhcpd -t refuses it.
	w := f.do("POST", "/v1/failover-peers", f.authHdr(), body, "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Equal(checks, []string{"S-peer-unused"}) {
		t.Fatalf("alone: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _, b := f.batch(t, tag, f.at(t, peerWithPool("new peer", "10.0.0.50", "10.0.0.60"))); code != 200 {
		t.Fatalf("post: %d %s", code, b)
	}
	if w := f.do("GET", f.at(t, "/v1/failover-peers/{failover-peer:new peer}"), f.authHdr(), ""); w.Code != 200 {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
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
	// The exact status per case: 400 for an L1 or shape error, 422 for a
	// grammar one; none reaches L3 (no S-peer-unused).
	for _, bad := range []struct {
		body string
		want int
	}{
		{`{}`, 400},
		{`{"name":"x","parent":"global"}`, 400},
		{`{"name":"x","statements":[{"text":"nonsense 1"}]}`, 422},
		{`{"name":"x","statements":[{"text":"option routers 10.0.0.1"}]}`, 422},
		{`{"name":"x","statements":[{"text":"port 647"},{"text":"port 648"}]}`, 422},
		{`{"name":"x","statements":[{"text":"port abc"}]}`, 422},
	} {
		w := f.do("POST", "/v1/failover-peers", f.authHdr(), bad.body, "If-Match", tag)
		if _, checks := problemOf(t, w.Body.Bytes()); w.Code != bad.want || slices.Contains(checks, "S-peer-unused") {
			t.Errorf("%s: %d, want %d: %s", bad.body, w.Code, bad.want, w.Body.String())
		}
	}
	// PATCH replaces the statements; a name renames the peer (renames: refs_test.go).
	w = f.do("PATCH", f.at(t, "/v1/failover-peers/{failover-peer:spare}"), f.authHdr(), `{"statements":[{"text":"primary"},{"text":"address 10.0.0.4"},{"text":"peer address 10.0.0.3"},{"text":"max-response-delay 60"},{"text":"max-unacked-updates 10"},{"text":"mclt 3600"},{"text":"split 128"}]}`, "If-Match", tag)
	if w.Code != 200 || !hasStatement(decodeObject(t, w), "address 10.0.0.4") {
		t.Fatalf("patch: %d %s", w.Code, w.Body.String())
	}
	tag = f.etagNow(t)
	if w := f.do("PATCH", f.at(t, "/v1/failover-peers/{failover-peer:spare}"), f.authHdr(), `{"name":""}`, "If-Match", tag); w.Code != 400 {
		t.Errorf("empty name: %d", w.Code)
	}
}

// A failover peer dhcpd -t refuses for its statements (no peer address; a
// primary without split or hba, or without mclt; a secondary with split)
// answers 422 S-peer-incomplete, even with a pool naming it.
func TestPeerIncompleteRefused(t *testing.T) {
	f, tag := peerFixture(t)
	for _, stmts := range []string{
		`[{"text":"secondary"}]`,
		`[{"text":"primary"},{"text":"peer address 10.0.0.8"},{"text":"mclt 3600"}]`,
		`[{"text":"primary"},{"text":"peer address 10.0.0.8"},{"text":"split 128"}]`,
		`[{"text":"secondary"},{"text":"peer address 10.0.0.8"},{"text":"split 128"}]`,
	} {
		id := model.NewID(model.KindFailoverPeer)
		code, _, body := f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/failover-peers","body":{"id":"`+id+`","name":"n","statements":`+stmts+`}},`+
			`{"method":"POST","path":"/v1/pools","body":{"subnet":"{subnet:10.0.0.0_24}","ranges":[{"low":"10.0.0.50","high":"10.0.0.60"}],"failover_peer":"`+id+`"}}]`))
		if _, checks := problemOf(t, body); code != 422 || !slices.Equal(checks, []string{"S-peer-incomplete"}) {
			t.Errorf("%s: %d %s", stmts, code, body)
		}
	}
	// A PATCH dropping the peer address of a used peer.
	w := f.do("PATCH", f.at(t, "/v1/failover-peers/{failover-peer:spare}"), f.authHdr(), `{"statements":[{"text":"primary"},{"text":"mclt 3600"},{"text":"split 128"}]}`, "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Equal(checks, []string{"S-peer-incomplete"}) {
		t.Errorf("patch: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
}

func TestPeerDelete(t *testing.T) {
	f, tag := peerFixture(t)
	w := f.do("DELETE", f.at(t, "/v1/failover-peers/{failover-peer:dhcp-failover}"), f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-ref-peer") {
		t.Fatalf("referenced: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	// Pool reference and peer go together in a batch.
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/pools/{pool:10.0.0.0_24/10.0.0.10-10.0.0.20}"},{"method":"DELETE","path":"/v1/failover-peers/{failover-peer:dhcp-failover}"}]`))
	if code != 200 || strings.Contains(rendered(t, f), "dhcp-failover") {
		t.Fatalf("batch: %d %s\n%s", code, body, rendered(t, f))
	}
	// Deleting a peer's only pool leaves the peer named by no pool.
	tag = f.etagNow(t)
	const sparePool = "/v1/pools/{pool:10.0.0.0_24/10.0.0.30-10.0.0.40}"
	w = f.do("DELETE", f.at(t, sparePool), f.authHdr(), "", "If-Match", tag)
	if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Equal(checks, []string{"S-peer-unused"}) {
		t.Fatalf("last pool: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _, body := f.batch(t, tag, f.at(t, `[{"method":"DELETE","path":"/v1/failover-peers/{failover-peer:spare}"},{"method":"DELETE","path":"`+sparePool+`"}]`)); code != 200 {
		t.Fatalf("batch spare: %d %s", code, body)
	}
	if w := f.do("DELETE", f.at(t, "/v1/failover-peers/{none:failover-peer}"), f.authHdr(), "", "If-Match", f.etagNow(t)); w.Code != 404 {
		t.Errorf("gone: %d", w.Code)
	}
}

func TestPeerBatchCreate(t *testing.T) {
	f, tag := peerFixture(t)
	id := model.NewID(model.KindFailoverPeer)
	peer := `{"id":"` + id + `","name":"n","statements":[{"text":"primary"},{"text":"address 10.0.0.2"},{"text":"peer address 10.0.0.3"},{"text":"max-response-delay 60"},{"text":"max-unacked-updates 10"},{"text":"mclt 3600"},{"text":"split 128"},{"text":"load balance max seconds 3"}]}`
	pool := `{"subnet":"{subnet:10.0.0.0_24}","ranges":[{"low":"10.0.0.50","high":"10.0.0.60"}],"failover_peer":"` + id + `"}`
	// The pool first names a peer id a later step creates: created_later.
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/pools","body":`+pool+`},{"method":"POST","path":"/v1/failover-peers","body":`+peer+`}]`))
	if code != 422 || !strings.Contains(string(body), "created_later") {
		t.Fatalf("pool first: %d %s", code, body)
	}
	code, _, body = f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/failover-peers","body":`+peer+`},{"method":"POST","path":"/v1/pools","body":`+pool+`}]`))
	out := rendered(t, f)
	if code != 200 || !strings.Contains(out, `failover peer "n";`) {
		t.Fatalf("batch: %d %s\n%s", code, body, out)
	}
}

// TestPeerNameEscapes takes peer names holding "/" and a double quote
// through the HTTP routes and the batch paths: the paths hold the peers'
// ids, so the names no longer need escaping there.
func TestPeerNameEscapes(t *testing.T) {
	f, tag := peerFixture(t)
	ida, idq := model.NewID(model.KindFailoverPeer), model.NewID(model.KindFailoverPeer)
	code, _, body := f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/failover-peers","body":`+peerBodyID(ida, `a/b`)+`},`+
		`{"method":"POST","path":"/v1/failover-peers","body":`+peerBodyID(idq, `q\"x`)+`},`+
		`{"method":"POST","path":"/v1/pools","body":{"subnet":"{subnet:10.0.0.0_24}","ranges":[{"low":"10.0.0.50","high":"10.0.0.60"}],"failover_peer":"`+ida+`"}},`+
		`{"method":"POST","path":"/v1/pools","body":{"subnet":"{subnet:10.0.0.0_24}","ranges":[{"low":"10.0.0.70","high":"10.0.0.80"}],"failover_peer":"`+idq+`"}}]`))
	if code != 200 {
		t.Fatalf("batch create: %d %s", code, body)
	}
	if out := rendered(t, f); !strings.Contains(out, "failover peer \"a/b\"\n{") || !strings.Contains(out, "failover peer \"q\\\"x\"\n{") ||
		!strings.Contains(out, `failover peer "a/b";`) || !strings.Contains(out, `failover peer "q\"x";`) {
		t.Fatalf("render:\n%s", out)
	}
	for _, name := range []string{`a/b`, `q"x`} {
		p := peerPath(idOf(t, f, "failover-peer:"+name))
		w := f.do("GET", p, f.authHdr(), "")
		if v := decodeObject(t, w); w.Code != 200 || v["name"] != name {
			t.Fatalf("GET %s: %d %s", p, w.Code, w.Body.String())
		}
		w = f.do("PATCH", p, f.authHdr(), `{"statements":[{"text":"secondary"},{"text":"address 10.0.0.7"},{"text":"peer address 10.0.0.8"},{"text":"max-response-delay 30"},{"text":"max-unacked-updates 10"}]}`, "If-Match", f.etagNow(t))
		if w.Code != 200 || !hasStatement(decodeObject(t, w), "address 10.0.0.7") {
			t.Fatalf("PATCH %s: %d %s", p, w.Code, w.Body.String())
		}
		// Referenced: HTTP DELETE is refused, naming the pool.
		tag = f.etagNow(t)
		w = f.do("DELETE", p, f.authHdr(), "", "If-Match", tag)
		if _, checks := problemOf(t, w.Body.Bytes()); w.Code != 422 || !slices.Contains(checks, "S-ref-peer") {
			t.Fatalf("DELETE %s: %d %s", p, w.Code, w.Body.String())
		}
		f.unchanged(t, tag)
		// Batch: PATCH by its escaped path.
		jp, _ := json.Marshal(p)
		code, _, body = f.batch(t, tag, `[{"method":"PATCH","path":`+string(jp)+`,"body":{"statements":[{"text":"secondary"},{"text":"address 10.0.0.6"},{"text":"peer address 10.0.0.8"},{"text":"max-response-delay 30"},{"text":"max-unacked-updates 10"}]}}]`)
		if code != 200 || strings.Count(rendered(t, f), "address 10.0.0.6;") != 1 {
			t.Fatalf("batch PATCH %s: %d %s", p, code, body)
		}
		code, _, body = f.batch(t, f.etagNow(t), `[{"method":"PATCH","path":`+string(jp)+`,"body":{"statements":[{"text":"secondary"},{"text":"address 10.0.0.5"},{"text":"peer address 10.0.0.8"},{"text":"max-response-delay 30"},{"text":"max-unacked-updates 10"}]}}]`)
		if code != 200 {
			t.Fatalf("batch PATCH %s: %d %s", p, code, body)
		}
	}
	// Batch DELETE by escaped path, each with its pool.
	code, _, body = f.batch(t, f.etagNow(t), f.at(t, `[{"method":"DELETE","path":"/v1/pools/{pool:10.0.0.0_24/10.0.0.50-10.0.0.60}"},{"method":"DELETE","path":"/v1/failover-peers/{failover-peer:a/b}"},`+
		`{"method":"DELETE","path":"/v1/pools/{pool:10.0.0.0_24/10.0.0.70-10.0.0.80}"},{"method":"DELETE","path":"/v1/failover-peers/{failover-peer:q"x}"}]`))
	if out := rendered(t, f); code != 200 || strings.Contains(out, "a/b") || strings.Contains(out, `q\"x`) {
		t.Fatalf("batch delete: %d %s\n%s", code, body, out)
	}
}
