package api

import (
	"slices"
	"testing"
	"time"
)

func qNames(t *testing.T, f *fixture, path, key, field string, want []string) {
	t.Helper()
	m, code := pageGet(t, f, path)
	if code != 200 || !slices.Equal(pageField(t, m, key, field), want) {
		t.Errorf("%s: %d %v, want %v", path, code, pageField(t, m, key, field), want)
	}
	wantPage(t, m, len(want), 0, nil)
}

func TestMoreListsPageNamed(t *testing.T) {
	const src = "key kz { algorithm hmac-sha256; secret \"RmFrZVNlY3JldEFBQUFBQUFB\"; }\n" +
		"key ka { algorithm hmac-sha256; secret \"RmFrZVNlY3JldEFBQUFBQUFB\"; }\n" +
		"zone zeta.example. { primary 192.0.2.1; key kz; }\n" +
		"zone alpha.example. { primary 192.0.2.1; key ka; }\n" +
		"option space zeta;\noption space alpha;\n" +
		"option zeta.z code 1 = text;\noption alpha.a code 1 = text;\n" +
		"class \"zc\" { lease limit 1; }\nclass \"ac\" { lease limit 1; }\n" +
		"subclass \"zc\" \"zz\";\nsubclass \"zc\" \"aa\";\nsubclass \"ac\" \"mm\";\n" +
		"failover peer \"zp\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
		"failover peer \"ap\" {\n\tprimary;\n\taddress 10.0.0.2;\n\tpeer address 10.0.0.3;\n\tmax-response-delay 60;\n\tmax-unacked-updates 10;\n\tmclt 3600;\n\tsplit 128;\n\tload balance max seconds 3;\n}\n" +
		"group \"zg\" {\n}\ngroup \"ag\" {\n}\n" +
		"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"zp\";\n\t\trange 10.0.0.10 10.0.0.20;\n\t}\n\tpool {\n\t\tfailover peer \"ap\";\n\t\trange 10.0.0.30 10.0.0.40;\n\t}\n}\n"
	f, _ := subnetFixture(t, src)
	f.srv.RegisterKeysZones()
	f.srv.RegisterOptionDefs()
	f.srv.RegisterClasses()
	f.srv.RegisterFailoverPeers()
	f.srv.RegisterGroups()
	for _, c := range []struct {
		path, key, field string
		order            []string
		q, qWant         string
	}{
		{"/v1/keys", "keys", "name", []string{"ka", "kz"}, "KZ", "kz"},
		{"/v1/zones", "zones", "name", []string{"alpha.example.", "zeta.example."}, "zeta", "zeta.example."},
		{"/v1/option-spaces", "option_spaces", "name", []string{"alpha", "zeta"}, "ZET", "zeta"},
		{"/v1/option-definitions", "option_definitions", "key", []string{"alpha.a", "zeta.z"}, "zeta.", "zeta.z"},
		{"/v1/classes", "classes", "name", []string{"ac", "zc"}, "zc", "zc"},
		{"/v1/subclasses", "subclasses", "data", []string{`"aa"`, `"mm"`, `"zz"`}, "MM", `"mm"`},
		{"/v1/failover-peers", "failover_peers", "name", []string{"ap", "zp"}, "ZP", "zp"},
		{"/v1/groups", "groups", "name", []string{"ag", "zg"}, "zg", "zg"},
	} {
		t.Run(c.path, func(t *testing.T) {
			pageCommon(t, f, c.path, c.key, c.field, c.order)
			qNames(t, f, c.path+"?q="+c.q, c.key, c.field, []string{c.qWant})
		})
	}
	// the class name of a subclass is matched too
	qNames(t, f, "/v1/subclasses?q=ac", "subclasses", "data", []string{`"mm"`})
}

func TestMoreListsPageStore(t *testing.T) {
	f := newLeaseFx(t)
	now := time.Now().UTC().Truncate(time.Second)
	// two leases, then both end: lease history
	body(t, f.put(snapBody(t, now, false, nil,
		fl("192.168.30.101", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:01"),
		fl("192.168.30.100", "active", lt(now.Add(time.Hour)), "", "aa:00:00:00:00:02"))), 200)
	body(t, f.put(snapBody(t, now.Add(time.Minute), false, nil)), 200)
	m, code := pageGet(t, f.fixture, "/v1/leases/history?limit=1&offset=1")
	if code != 200 || len(m["leases"].([]any)) != 1 {
		t.Fatalf("history window: %d %v", code, m)
	}
	wantPage(t, m, 2, 1, float64(1))
	m, _ = pageGet(t, f.fixture, "/v1/leases/history?q=192.168.30.100")
	if len(m["leases"].([]any)) != 1 {
		t.Errorf("history q: %v", m)
	}
	wantPage(t, m, 1, 0, nil)
	if w := f.do("GET", "/v1/leases/history?limit=0", f.authHdr(), ""); w.Code != 400 {
		t.Errorf("history limit: %d", w.Code)
	}
	// deployments and revisions
	m, code = pageGet(t, f.fixture, "/v1/revisions?limit=1")
	if code != 200 {
		t.Fatalf("revisions: %d", code)
	}
	pg := m["page"].(map[string]any)
	if pg["limit"] != float64(1) || len(m["revisions"].([]any)) > 1 {
		t.Errorf("revisions page %v", m)
	}
	m, code = pageGet(t, f.fixture, "/v1/deployments?limit=1")
	if code != 200 || m["page"] == nil {
		t.Errorf("deployments page %v", m)
	}
	for _, p := range []string{"/v1/revisions", "/v1/deployments"} {
		if w := f.do("GET", p+"?offset=-1", f.authHdr(), ""); w.Code != 400 {
			t.Errorf("%s offset: %d", p, w.Code)
		}
	}
}

func TestMoreListsPageWatchLifecycle(t *testing.T) {
	f, h1, h2 := lifecycleFx(t)
	f.srv.RegisterWatches()
	m, _ := pageGet(t, f.fixture, "/v1/lifecycle?limit=1&offset=1")
	if got := itemIDs(m); !slices.Equal(got, []string{h2}) {
		t.Errorf("lifecycle window %v", got)
	}
	wantPage(t, m, 2, 1, float64(1))
	if c := m["counts"].(map[string]any); c["active"] == nil {
		t.Errorf("counts %v", c)
	}
	m, _ = pageGet(t, f.fixture, "/v1/lifecycle?state=stale&limit=5")
	wantPage(t, m, 1, 0, float64(5))
	_ = h1
	m, _ = pageGet(t, f.fixture, "/v1/watches?limit=1")
	if len(m["items"].([]any)) != 1 || m["page"].(map[string]any)["total"].(float64) < 2 {
		t.Errorf("watches %v", m)
	}
}

func TestMoreListsPageComments(t *testing.T) {
	f, tag := commentFixture(t, regionSrc)
	_, _, tag = f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, `{"anchor":"{host:a}","position":"before","text":"# one"}`))
	f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, `{"anchor":"{host:b}","position":"before","text":"# two"}`))
	m, code := pageGet(t, f, "/v1/comments?limit=1&offset=1")
	if code != 200 || len(m["comments"].([]any)) != 1 {
		t.Fatalf("%d %v", code, m)
	}
	wantPage(t, m, 2, 1, float64(1))
}
