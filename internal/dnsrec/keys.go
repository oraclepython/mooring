package dnsrec

import (
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/dnsclient"
	"github.com/oraclepython/mooring/internal/live"
)

func keyID(s string) string {
	return strings.ToLower(strings.TrimSuffix(strings.Trim(s, `"`), "."))
}

// ZoneKey returns the TSIG key named keyName from m: algorithm from the key
// block's "algorithm" param, secret from live.KeySecretList(m) by Name.
// Names compare without quotes and trailing dot, case-insensitively. Errors
// never carry the secret.
func ZoneKey(m *model.Model, keyName string) (dnsclient.Key, error) {
	want := keyID(keyName)
	var secret, name string
	found := false
	for _, ks := range live.KeySecretList(m) {
		if keyID(ks.Name) == want {
			secret, name, found = ks.Secret, ks.Name, true
			break
		}
	}
	var alg string
	var block bool
	if m != nil && m.Global != nil {
		for _, gi := range m.Global.Body { // dhcpd declares TSIG keys at the top level
			k, ok := gi.(*model.Key)
			if !ok || block || keyID(k.Name) != want {
				continue
			}
			block = true
			for _, it := range k.Body {
				if p, ok := it.(*model.Param); ok && p.Name == "algorithm" && len(p.Args) == 1 {
					alg = strings.Trim(p.Args[0].Canonical(), `"`)
				}
			}
		}
	}
	if !block {
		return dnsclient.Key{}, fmt.Errorf("key %q not found", keyName)
	}
	if !found || secret == "" {
		return dnsclient.Key{}, fmt.Errorf("key %q has no secret", keyName)
	}
	return dnsclient.Key{Name: strings.Trim(name, `"`), Algorithm: alg, Secret: secret}, nil
}
