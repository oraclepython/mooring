package api

import (
	"encoding/json"
	"testing"
)

func TestPatchSameNameSummary(t *testing.T) {
	const src = "key k1 {\n\talgorithm hmac-sha256;\n\tsecret AAAA;\n}\n" +
		"class \"c1\" {\n\tmatch hardware;\n}\n" +
		"failover peer \"fp\" {\n\tprimary;\n\taddress 10.0.0.1;\n\tport 647;\n\tpeer address 10.0.0.2;\n\tpeer port 647;\n\tmclt 3600;\n\tsplit 128;\n}\n" +
		"host h1 { hardware ethernet 02:00:00:00:00:01; }\n" +
		"subnet 10.0.0.0 netmask 255.255.255.0 {\n\tpool {\n\t\tfailover peer \"fp\";\n\t\trange 10.0.0.100 10.0.0.120;\n\t}\n}\n"
	for _, tc := range []struct{ ref, path, name, want string }{
		{"host:h1", "/v1/reservations/", "h1", "edit reservation h1"},
		{"key:k1", "/v1/keys/", "k1", "edit key k1"},
		{"class:c1", "/v1/classes/", "c1", "edit class c1"},
		{"failover-peer:fp", "/v1/failover-peers/", "fp", "edit failover peer fp"},
	} {
		t.Run(tc.ref, func(t *testing.T) {
			f, tag := hostFixture(t, src)
			f.srv.RegisterKeysZones()
			f.srv.RegisterClasses()
			f.srv.RegisterFailoverPeers()
			// A second field keeps the write from being a no-op, which stores nothing.
			extra := map[string]string{
				"host:h1":          `"mac":"02:00:00:00:00:02"`,
				"key:k1":           `"secret":"BBBB"`,
				"class:c1":         `"statements":[{"text":"match hardware"},{"text":"lease limit 2"}]`,
				"failover-peer:fp": `"statements":[{"text":"primary"},{"text":"address 10.0.0.1"},{"text":"port 647"},{"text":"peer address 10.0.0.2"},{"text":"peer port 647"},{"text":"mclt 1800"},{"text":"split 128"}]`,
			}[tc.ref]
			// Not f.write: it wants the global answer's fields.
			w := f.do("PATCH", tc.path+idOf(t, f, tc.ref), f.authHdr(), `{"name":"`+tc.name+`",`+extra+`}`, "If-Match", tag)
			if w.Code != 200 {
				t.Fatalf("PATCH: %d %s", w.Code, w.Body.String())
			}
			if s := lastSummaries(t, f); len(s) == 0 || s[len(s)-1] != tc.want {
				t.Errorf("summaries %q, want last %q", s, tc.want)
			}
		})
	}
}

func TestBatchSameNameSummary(t *testing.T) {
	f, tag := batchFixture(t)
	ops := f.at(t, `[{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"name":"a","mac":"02:00:00:00:00:aa"}}]`)
	w := f.do("POST", "/v1/draft/batch?dry_run=true", f.authHdr(), `{"operations":`+ops+`}`, "If-Match", tag)
	if w.Code != 200 {
		t.Fatalf("dry run: %d %s", w.Code, w.Body.String())
	}
	var dry map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &dry); err != nil {
		t.Fatal(err)
	}
	code, m, body := f.batch(t, tag, ops)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	for name, got := range map[string][]string{"dry run": resultSummaries(t, dry), "batch": resultSummaries(t, m), "stored": lastSummaries(t, f)} {
		if len(got) != 1 || got[0] != "edit reservation a" {
			t.Errorf("%s: %q", name, got)
		}
	}
}
