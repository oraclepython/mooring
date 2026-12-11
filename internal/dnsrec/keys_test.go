package dnsrec

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func keyModel(t *testing.T, src string) *model.Model {
	t.Helper()
	m, _, err := model.FromFileNoSemantic(src)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestZoneKey(t *testing.T) {
	m := keyModel(t, "key md5k { algorithm hmac-md5; secret \"c2VjcmV0MQ==\"; }\nkey \"Sha.K\" { algorithm HMAC-SHA256; secret \"c2VjcmV0Mg==\"; }\n")
	k, err := ZoneKey(m, "md5k.")
	if err != nil || k.Name != "md5k" || k.Algorithm != "hmac-md5" || k.Secret != "c2VjcmV0MQ==" {
		t.Fatalf("md5: %+v %v", k, err)
	}
	k, err = ZoneKey(m, `"sha.k"`)
	if err != nil || k.Algorithm != "HMAC-SHA256" || k.Secret != "c2VjcmV0Mg==" {
		t.Fatalf("sha256: %+v %v", k, err)
	}
}

func TestZoneKeyMissing(t *testing.T) {
	m := keyModel(t, "key a { algorithm hmac-md5; secret \"c2VjcmV0MQ==\"; }\nkey nosecret { algorithm hmac-md5; }\n")
	if _, err := ZoneKey(m, "b"); err == nil || err.Error() != `key "b" not found` {
		t.Fatalf("not found: %v", err)
	}
	_, err := ZoneKey(m, "nosecret")
	if err == nil || err.Error() != `key "nosecret" has no secret` || strings.Contains(err.Error(), "c2VjcmV0") {
		t.Fatalf("no secret: %v", err)
	}
}
