package api

import (
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// regionSrc has a subnet with a pool and two placed hosts, and a key with a
// zone using it.
const regionSrc = "key k1 { algorithm hmac-sha256; secret \"RmFrZVNlY3JldEFBQUFBQUFB\"; }\n" +
	"zone example.org. { primary 192.0.2.1; key k1; }\n" +
	"subnet 192.0.2.0 netmask 255.255.255.0 {\n\tpool {\n\t\trange 192.0.2.100 192.0.2.200;\n\t}\n}\n" +
	"host a { hardware ethernet 02:00:00:00:00:01; fixed-address 192.0.2.5; }\n" +
	"host b { hardware ethernet 02:00:00:00:00:02; fixed-address 192.0.2.6; }\n"

// TestBatchDeleteSubnetHostsPools deletes a subnet's hosts, pools and the
// subnet in one batch; each delete alone is refused.
func TestBatchDeleteSubnetHostsPools(t *testing.T) {
	f, tag := subnetFixture(t, regionSrc)
	f.srv.RegisterKeysZones()
	f.srv.RegisterOptionDefs()
	if w := f.do("DELETE", f.at(t, "/v1/subnets/{subnet:192.0.2.0_24}"), f.authHdr(), "", "If-Match", tag); w.Code != 409 {
		t.Fatalf("single delete: %d %s", w.Code, w.Body.String())
	}
	code, _, body := f.batch(t, tag, f.at(t, `[
		{"method":"DELETE","path":"/v1/reservations/{host:a}"},
		{"method":"DELETE","path":"/v1/reservations/{host:b}"},
		{"method":"DELETE","path":"/v1/pools/{pool:192.0.2.0_24/192.0.2.100-192.0.2.200}"},
		{"method":"DELETE","path":"/v1/subnets/{subnet:192.0.2.0_24}"}]`))
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	out := rendered(t, f)
	for _, gone := range []string{"subnet 192.0.2.0", "host a", "host b", "pool"} {
		if strings.Contains(out, gone) {
			t.Errorf("%q still rendered:\n%s", gone, out)
		}
	}
	if !strings.Contains(out, "zone example.org.") {
		t.Errorf("zone lost:\n%s", out)
	}
}

// TestBatchAddKeyAndZone adds a key and the zone that uses it in one batch;
// the zone alone is refused (unknown_key: no key has the id), and so is the
// zone before the key (created_later: the batch order check, leg 13b).
func TestBatchAddKeyAndZone(t *testing.T) {
	f, tag := keyFixture(t)
	k9 := model.NewID(model.KindKey)
	zone := `{"method":"POST","path":"/v1/zones","body":{"name":"new.example.","primary":["192.168.10.10"],"key":"` + k9 + `"}}`
	key := `{"method":"POST","path":"/v1/keys","body":{"id":"` + k9 + `","name":"k9","algorithm":"hmac-sha256","secret":"` + fakeSecretA + `"}}`
	if w := f.do("POST", "/v1/zones", f.authHdr(), `{"name":"new.example.","primary":["192.168.10.10"],"key":"`+k9+`"}`, "If-Match", tag); w.Code != 422 || !strings.Contains(w.Body.String(), "unknown_key") {
		t.Fatalf("zone alone: %d %s", w.Code, w.Body.String())
	}
	f.unchanged(t, tag)
	if code, _, body := f.batch(t, tag, `[`+zone+`,`+key+`]`); code != 422 || !strings.Contains(string(body), "created_later") {
		t.Fatalf("zone before key in one batch: %d %s", code, body)
	}
	f.unchanged(t, tag)
	code, _, body := f.batch(t, tag, `[`+key+`,`+zone+`]`)
	if code != 200 {
		t.Fatalf("batch: %d %s", code, body)
	}
	if strings.Contains(string(body), fakeSecretA) {
		t.Errorf("secret in the batch answer")
	}
	if w := f.do("GET", f.at(t, "/v1/zones/{zone:new.example.}"), f.authHdr(), ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"k9"`) {
		t.Errorf("zone: %d %s", w.Code, w.Body.String())
	}
}

// TestBatchDeleteThenCode pins which code an operation gets after an earlier
// DELETE of the same thing: undoes_earlier when it re-adds the deleted item,
// targets_deleted when it edits the deleted item, and a plain refusal when it
// adds into a container the batch already deleted (nothing to conflict with:
// 422 unknown_subnet for a pool). A re-added pool or zone is the deleted one only
// when the request gives its id (POOLID, ZONEID); a new id is a new entity.
func TestBatchDeleteThenCode(t *testing.T) {
	sn, pl := "/v1/subnets/{subnet:192.0.2.0_24}", "/v1/pools/{pool:192.0.2.0_24/192.0.2.100-192.0.2.200}"
	for _, tc := range []struct{ name, ops, code string }{
		{"host delete, patch", `[{"method":"DELETE","path":"/v1/reservations/{host:a}"},
			{"method":"PATCH","path":"/v1/reservations/{host:a}","body":{"client_id":"01:aa"}}]`, "targets_deleted"},
		{"pool delete, patch", `[{"method":"DELETE","path":"` + pl + `"},
			{"method":"PATCH","path":"` + pl + `","body":{"permits":[{"permit":"allow","text":"known-clients"}]}}]`, "targets_deleted"},
		{"pool delete, re-add", `[{"method":"DELETE","path":"` + pl + `"},
			{"method":"POST","path":"/v1/pools","body":{"id":"POOLID","subnet":"SUBID","ranges":[{"low":"192.0.2.100","high":"192.0.2.200"}]}}]`, "id_taken"},
		{"subnet delete, pool add (422: the subnet is gone)", `[{"method":"DELETE","path":"/v1/reservations/{host:a}"},{"method":"DELETE","path":"/v1/reservations/{host:b}"},
			{"method":"DELETE","path":"` + pl + `"},{"method":"DELETE","path":"` + sn + `"},
			{"method":"POST","path":"/v1/pools","body":{"subnet":"SUBID","ranges":[{"low":"192.0.2.10","high":"192.0.2.20"}]}}]`, "unknown_subnet"},
		{"subnet delete, patch", `[{"method":"DELETE","path":"` + sn + `"},
			{"method":"PATCH","path":"` + sn + `","body":{"statements":[]}}]`, "targets_deleted"},
		{"key delete, patch", `[{"method":"DELETE","path":"/v1/zones/{zone:example.org.}"},{"method":"DELETE","path":"/v1/keys/{key:k1}"},
			{"method":"PATCH","path":"/v1/keys/{key:k1}","body":{"algorithm":"hmac-sha512"}}]`, "targets_deleted"},
		{"zone delete, re-add", `[{"method":"DELETE","path":"/v1/zones/{zone:example.org.}"},
			{"method":"POST","path":"/v1/zones","body":{"id":"ZONEID","name":"example.org.","primary":["192.168.10.10"],"key":"K1ID"}}]`, "id_taken"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, tag := subnetFixture(t, regionSrc)
			f.srv.RegisterKeysZones()
			subs, pools := f.subnetIDs()
			ops := strings.NewReplacer("K1ID", idOf(t, f, "key:k1"), "ZONEID", idOf(t, f, "zone:example.org."), "SUBID", subs["192.0.2.0_24"], "POOLID", pools["192.0.2.0_24/192.0.2.100-192.0.2.200"]).Replace(tc.ops)
			code, _, body := f.batch(t, tag, f.at(t, ops))
			_, checks := problemOf(t, body)
			want := 422
			if tc.code == "id_taken" {
				want = 409 // R7-c: the base still holds the deleted entity's id
			}
			if code != want || !slices.Contains(strings.Split(string(body), `"`), tc.code) {
				t.Errorf("got %d %v, want %d %s: %s", code, checks, want, tc.code, body)
			}
		})
	}
}
