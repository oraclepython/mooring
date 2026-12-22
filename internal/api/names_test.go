package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// namesSrc holds one named entity of every family a write route can address.
const namesSrc = "option space sp;\n" +
	"option sp.a code 1 = text;\n" +
	"key k1 {\n\talgorithm hmac-md5;\n\tsecret \"c2VjcmV0\";\n}\n" +
	"zone example.org. {\n\tprimary 192.0.2.1;\n\tkey k1;\n}\n" +
	"class \"c\" {\n\tmatch if option host-name = \"a\";\n}\n" +
	"subclass \"c\" \"x\";\n" +
	"failover peer \"fp\" {\n\tprimary;\n\taddress 192.0.2.2;\n\tpeer address 192.0.2.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"shared-network sn {\n\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t}\n}\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"fp\";\n\t\trange 192.0.2.10 192.0.2.20;\n\t}\n}\n" +
	"group \"g\" {\n\tdefault-lease-time 60;\n}\n" +
	"host h1 {\n\thardware ethernet 02:00:00:00:00:01;\n\tfixed-address 192.0.2.5;\n}\n" +
	"# a comment\n" +
	"if known {\n\tdefault-lease-time 5;\n}\n"

const (
	namesIfBody  = `{"kind":"if","expr":{"call":"known"}}`
	namesNoStmts = `{"statements":[]}`
)

// namesFamilies is, per family of a write route with an entity in its path,
// the name of that entity in namesSrc and a body its PATCH (or PUT) takes.
// A new family is added here.
var namesFamilies = map[string]struct{ name, body string }{
	"option-spaces":      {"sp", `{"hash_size":7}`},
	"option-definitions": {"sp.a", `{"code":2}`},
	"keys":               {"k1", `{"algorithm":"hmac-sha256"}`},
	"zones":              {"example.org.", `{"primary":["192.0.2.4"]}`},
	"classes":            {"c", namesNoStmts},
	"subclasses":         {"x", namesNoStmts},
	"shared-networks":    {"sn", namesNoStmts},
	"subnets":            {"192.0.2.0_24", namesNoStmts},
	"pools":              {"192.0.2.10-192.0.2.20", namesNoStmts},
	"groups":             {"g", namesNoStmts},
	"reservations":       {"h1", namesNoStmts},
	"failover-peers":     {"fp", namesNoStmts},
	"blocks":             {"known", `{"expr":{"call":"static"}}`}, // an if block has no name: its condition
	"comments":           {"a comment", `{"text":"# b"}`},         // nor has a comment: its text
	"profile/subnets":    {"192.0.2.0_24", `{"static_range":"192.0.2.2-192.0.2.9","reservation_range":"192.0.2.30-192.0.2.39"}`},
}

func namesFixture(t *testing.T) (*fixture, string) {
	t.Helper()
	f, tag := ns10FixtureSrc(t, namesSrc)
	f.srv.RegisterSharedNetworks()
	f.srv.RegisterGroups()
	f.srv.RegisterClasses()
	f.srv.RegisterFailoverPeers()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterKeysZones()
	f.srv.RegisterComments()
	f.srv.RegisterBlocks()
	f.byID = true
	return f, tag
}

// entityVar splits a route's pattern at the variable in the entity's place
// (the third segment, the fourth under /v1/profile/): its family and what
// follows it. ok is false for a route without one.
func entityVar(pattern string) (family string, rest []string, ok bool) {
	seg := strings.Split(strings.TrimPrefix(pattern, "/v1/"), "/")
	at := 1
	if seg[0] == "profile" {
		at = 2
	}
	if len(seg) <= at || !strings.HasPrefix(seg[at], "{") {
		return "", nil, false
	}
	return strings.Join(seg[:at], "/"), seg[at+1:], true
}

// TestWriteRoutesRefuseNames: every write route refuses the name of an
// existing entity in place of its id, alone and as a batch operation: 400
// invalid_id, or for a block or a comment, whose id is looked up, 404.
func TestWriteRoutesRefuseNames(t *testing.T) {
	f, tag := namesFixture(t)
	registered := f.srv.Routes()
	n := 0
	for _, rt := range f.srv.writes {
		family, rest, ok := entityVar(rt.pattern)
		if !ok {
			continue
		}
		route := rt.method + " " + rt.pattern
		if !slices.Contains(registered, route) { // else the mux answers 404 by itself
			t.Errorf("%s: not registered in the fixture", route)
			continue
		}
		fam, ok := namesFamilies[family]
		if !ok {
			t.Errorf("%s: no entry for family %q in namesFamilies", route, family)
			continue
		}
		path := "/v1/" + family + "/" + url.PathEscape(fam.name)
		var tail, body string
		if len(rest) > 0 {
			tail = rest[0]
			path += "/" + tail
		}
		switch {
		case tail == "options":
			path += "/routers"
			if rt.method == http.MethodPut {
				body = `{"value":"192.0.2.1"}`
			}
		case tail == "statements":
			body = `{"statement":"default-lease-time 5"}`
		case tail == "blocks" && rt.method == http.MethodPost:
			body = namesIfBody
		case tail == "" && rt.method == http.MethodDelete:
		case tail == "" && (rt.method == http.MethodPatch || rt.method == http.MethodPut):
			body = fam.body
		default:
			t.Errorf("%s: no body for this shape of route", route)
			continue
		}
		n++
		want, lookedUp := http.StatusBadRequest, family == "blocks" || family == "comments"
		if lookedUp {
			want = http.StatusNotFound
			// The 404 is about the id only if the real one does not get it.
			g, gtag := namesFixture(t)
			p := strings.Replace(path, "/"+url.PathEscape(fam.name), "/"+url.PathEscape(realID(t, g, family)), 1)
			if w := g.do(rt.method, p, g.authHdr(), body, "If-Match", gtag); w.Code == http.StatusNotFound {
				t.Errorf("%s: %s: %d %s with the real id", route, p, w.Code, w.Body.String())
			}
		}
		// refused reports whether an answer refuses the name as a name.
		refused := func(code int, got []byte) bool {
			return code == want && (lookedUp || slices.Contains(problemCodes(t, got), "invalid_id"))
		}
		w := f.do(rt.method, path, f.authHdr(), body, "If-Match", tag)
		if !refused(w.Code, w.Body.Bytes()) {
			t.Errorf("%s: %s: %d %s, want %d", route, path, w.Code, w.Body.String(), want)
		}
		op := map[string]any{"method": rt.method, "path": path}
		if body != "" {
			op["body"] = json.RawMessage(body)
		}
		ops, err := json.Marshal([]any{op})
		if err != nil {
			t.Fatal(err)
		}
		code, _, got := f.batch(t, tag, string(ops))
		paths, _ := problemOf(t, got)
		if !refused(code, got) || (!lookedUp && (len(paths) == 0 || !strings.HasPrefix(paths[0], "operations[0]"))) {
			t.Errorf("%s: batch of %s: %d %s, want %d at operations[0]", route, path, code, got, want)
		}
		f.unchanged(t, tag)
		tag = f.etagNow(t) // so that one accepted write does not refuse the rest
	}
	if n < 40 {
		t.Errorf("only %d routes checked", n)
	}
}

// realID is the id of the fixture's if block or comment.
func realID(t *testing.T, f *fixture, family string) string {
	t.Helper()
	if family == "comments" {
		l, _ := f.getJSON(t, "/v1/comments")["comments"].([]any)
		if len(l) != 1 {
			t.Fatalf("comments: %v", l)
		}
		return l[0].(map[string]any)["id"].(string)
	}
	bs := model.Blocks(headModel(t, f))
	if len(bs) != 1 {
		t.Fatalf("blocks: %d", len(bs))
	}
	return model.BlockID(bs[0].Block)
}

// TestWriteRoutesRefuseNamesBlockBody: the body TestWriteRoutesRefuseNames
// posts to the …/blocks routes is one they take with the entity's id.
func TestWriteRoutesRefuseNamesBlockBody(t *testing.T) {
	f, tag := namesFixture(t)
	m := headModel(t, f)
	ids := map[string]string{}
	for _, x := range model.MooringIDs(m) {
		switch n := x.Item.(type) {
		case *model.Subnet:
			if model.SubnetKey(n) == "192.0.2.0_24" {
				ids["subnets"] = n.ID
			}
		case *model.Pool:
			ids["pools"] = n.ID
		case *model.SharedNetwork:
			ids["shared-networks"] = n.ID
		case *model.Group:
			ids["groups"] = n.ID
		case *model.Host:
			ids["reservations"] = n.ID
		case *model.Class:
			ids["classes"] = n.ID
		case *model.Subclass:
			ids["subclasses"] = n.ID
		}
	}
	for _, b := range model.Blocks(m) {
		ids["blocks"] = model.BlockID(b.Block)
	}
	n := 0
	for _, rt := range f.srv.writes {
		family, rest, ok := entityVar(rt.pattern)
		if !ok || rt.method != http.MethodPost || !slices.Equal(rest, []string{"blocks"}) {
			continue
		}
		n++
		code, got, next := f.bwrite(t, rt.method, "/v1/"+family+"/"+ids[family]+"/blocks", tag, namesIfBody)
		if code != http.StatusCreated {
			t.Errorf("%s with id %q: %d %v", rt.pattern, ids[family], code, got)
		}
		tag = next
	}
	if n < 8 {
		t.Errorf("only %d block routes checked", n)
	}
}
