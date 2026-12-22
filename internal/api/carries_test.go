package api

import (
	"net/url"
	"strings"
	"testing"
)

// branchSrc declares keys and a zone only inside the elsif and else
// branches of a conditional (dhcpd allows key and zone there; a host or a
// subnet cannot be declared in a branch).
const branchSrc = "if option host-name = \"a\" {\n\tdefault-lease-time 600;\n" +
	"} elsif option host-name = \"b\" {\n\tzone z.example. {\n\t\tprimary 10.0.0.1;\n\t}\n" +
	"} else {\n\tkey k2 {\n\t\talgorithm hmac-sha256;\n\t\tsecret " + fakeSecretA + ";\n\t}\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n}\n"

// TestLookupsWalkBranches (6b carry): key and zone lookups and the POST
// duplicate check walk elsif and else branches; the parent is the branch
// by its block's ID ("if=.../else", leg 7b), which parseParent refuses.
func TestLookupsWalkBranches(t *testing.T) {
	f, tag := hostFixture(t, branchSrc)
	f.srv.RegisterKeysZones()
	k := decodeObject(t, f.do("GET", f.at(t, "/v1/keys/{key:k2}"), f.authHdr(), ""))
	block, ok := strings.CutSuffix(k["parent"].(string), "/else")
	if k["name"] != "k2" || !ok || !strings.HasPrefix(block, "if=") {
		t.Fatalf("key in else: %v", k)
	}
	z := decodeObject(t, f.do("GET", f.at(t, "/v1/zones/{zone:z.example}"), f.authHdr(), ""))
	if z["name"] != "z.example." || z["parent"] != block+"/elsif/0" {
		t.Fatalf("zone in elsif: %v", z)
	}
	if code, m := f.write(t, "POST", "/v1/keys", tag, `{"name":"K2","algorithm":"hmac-sha256","secret":"`+fakeSecretB+`"}`); code != 409 {
		t.Errorf("duplicate key: %d %v", code, m)
	}
	if code, m := f.write(t, "POST", "/v1/zones", tag, `{"name":"Z.example.","primary":["10.0.0.2"]}`); code != 409 {
		t.Errorf("duplicate zone: %d %v", code, m)
	}
	if _, errs := parseParent([]byte(`"` + block + `/else"`)); len(errs) != 1 || errs[0].Code != "invalid_value" {
		t.Errorf("parseParent(block:...) = %v", errs)
	}
}

// TestPoolParentLabel: the pool view's parent is the enclosing subnet's
// id, not a key path.
func TestPoolParentLabel(t *testing.T) {
	f, _ := subnetFixture(t, poolSrc)
	m := decodeObject(t, f.do("GET", f.at(t, pool1), f.authHdr(), ""))
	if m["parent"] != idOf(t, f, "subnet:10.0.0.0_24") {
		t.Errorf("pool parent %v", m["parent"])
	}
}

// regionsSrc has one of each region that gained endpoints in leg 7a, and
// a conditional, whose comments stay read-only (leg 7b).
const regionsSrc = "shared-network sn {\n\tdefault-lease-time 600;\n\tsubnet 10.1.0.0 netmask 255.255.255.0 {\n\t}\n}\n" +
	"group {\n\tmax-lease-time 700;\n\thost g1 {\n\t\tfixed-address 10.0.0.5;\n\t}\n}\n" +
	"class \"byid\" {\n\tmatch pick-first-value (option dhcp-client-identifier, hardware);\n\tlease limit 4;\n}\n" +
	"subclass \"byid\" \"abc\" {\n\toption routers 10.0.0.1;\n}\n" +
	"failover peer \"fp\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
	"if option host-name = \"a\" {\n\t# in a branch\n\tdefault-lease-time 800;\n}\n" +
	"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"fp\";\n\t\trange 10.0.0.10 10.0.0.20;\n\t}\n}\n"

// TestCommentAnchorsNewRegions (6b carry): shared networks, groups,
// classes, subclasses and failover peers have anchors, and so do the lines
// of their bodies; a comment there is added, listed, rendered and deleted.
// A conditional's comments stay read-only, with a message that no longer
// names a leg.
func TestCommentAnchorsNewRegions(t *testing.T) {
	f, tag := commentFixture(t, regionsSrc)
	f.srv.RegisterGroups()
	gs := groupList(t, f)
	if len(gs) != 1 {
		t.Fatalf("groups %v", gs)
	}
	gid := gs[0]["id"].(string)
	for i, a := range []string{
		"{shared-network:sn}", gid, "{class:byid}", `{subclass:byid/"abc"}`, "{failover-peer:fp}",
		"statement:{shared-network:sn}/default-lease-time 600", "statement:" + gid + "/max-lease-time 700",
		"statement:{class:byid}/lease limit 4", `option:{subclass:byid/"abc"}/routers`, "statement:{failover-peer:fp}/mclt 3600",
	} {
		text := "# c" + string(rune('a'+i))
		a = f.at(t, a)
		body := `{"anchor":` + jsonString(a) + `,"position":"before","text":"` + text + `"}`
		code, m, et := f.cwrite(t, "POST", "/v1/comments", tag, body)
		if code != 201 {
			t.Fatalf("POST at %s: %d %v", a, code, m)
		}
		rows := f.listComments(t, "?anchor="+url.QueryEscape(a))
		if len(rows) != 1 || rows[0].Text != text || rows[0].ReadOnly {
			t.Fatalf("listed at %s: %v", a, rows)
		}
		if !strings.Contains(f.export(t), text) {
			t.Fatalf("%s: not rendered", a)
		}
		code, m, et = f.cwrite(t, "DELETE", "/v1/comments/"+rows[0].ID, et, "")
		if code != 200 || len(find(f.listComments(t, ""), text)) != 0 {
			t.Fatalf("DELETE at %s: %d %v", a, code, m)
		}
		tag = et
	}
	// Leg 7b: a comment in a block's branch is anchored by the block's ID
	// and writable.
	rows := find(f.listComments(t, ""), "# in a branch")
	if len(rows) != 1 || rows[0].ReadOnly || !strings.HasPrefix(rows[0].Anchor, "statement:if=") ||
		!strings.HasPrefix(rows[0].Label, "statement:block:if=") {
		t.Fatalf("branch comment %v", rows)
	}
	code, m, _ := f.cwrite(t, "DELETE", "/v1/comments/"+rows[0].ID, tag, "")
	if code != 200 {
		t.Errorf("branch comment delete: %d %v", code, m)
	}
}

// TestCommentInlineTrailingNewRegions: an inline and a trailing comment on
// each new region anchor are added, listed at their position, rendered and
// deleted.
func TestCommentInlineTrailingNewRegions(t *testing.T) {
	f, tag := commentFixture(t, regionsSrc)
	f.srv.RegisterGroups()
	gid := groupList(t, f)[0]["id"].(string)
	for _, r := range []struct{ label, anchor string }{
		{"shared-network:sn", "{shared-network:sn}"}, {"group:" + gid, gid}, {"class:byid", "{class:byid}"},
		{`subclass:byid/"abc"`, `{subclass:byid/"abc"}`}, {"failover-peer:fp", "{failover-peer:fp}"},
	} {
		a := r.label
		for _, pos := range []string{"inline", "trailing"} {
			text := "# " + pos + " on " + a
			anchor := f.at(t, r.anchor)
			body := `{"anchor":` + jsonString(anchor) + `,"position":"` + pos + `","text":` + jsonString(text) + `}`
			code, m, et := f.cwrite(t, "POST", "/v1/comments", tag, body)
			if code != 201 {
				t.Fatalf("POST %s at %s: %d %v", pos, a, code, m)
			}
			rows := find(f.listComments(t, "?anchor="+url.QueryEscape(anchor)), text)
			if len(rows) != 1 || rows[0].Position != pos || rows[0].ReadOnly {
				t.Fatalf("listed %s at %s: %v", pos, a, rows)
			}
			if !strings.Contains(f.export(t), text) {
				t.Fatalf("%s at %s: not rendered", pos, a)
			}
			code, m, et = f.cwrite(t, "DELETE", "/v1/comments/"+rows[0].ID, et, "")
			if code != 200 {
				t.Fatalf("DELETE %s at %s: %d %v", pos, a, code, m)
			}
			tag = et
		}
	}
}
