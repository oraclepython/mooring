package semantic

import (
	"fmt"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/catalogue"
	"github.com/oraclepython/mooring/internal/conf/model"
)

// CheckKeyAlgorithm is the key algorithm check (D9).
const CheckKeyAlgorithm CheckID = "S-key-algorithm"

const srcKeyAlgorithm = "common/parse.c parse_key (the algorithm is read as any host name, so dhcpd -t accepts it) and " +
	"omapip/isclib.c isclib_make_dst_key (an algorithm outside hmac-md5, hmac-sha1, hmac-sha224, hmac-sha256, hmac-sha384, " +
	"hmac-sha512 fails only when the key signs a DNS update, silently apart from a log line)"

// tsigLongSuffix is the registry suffix dhcpd also accepts after an
// algorithm name ("hmac-md5.sig-alg.reg.int").
const tsigLongSuffix = ".sig-alg.reg.int"

// knownTSIG reports whether alg is a TSIG algorithm dhcpd can sign with:
// an entry of catalogue.TSIGAlgorithms, alone or with the long suffix,
// compared case-insensitively as dhcpd does.
func knownTSIG(alg string) bool {
	alg = strings.ToLower(strings.TrimSuffix(strings.ToLower(alg), tsigLongSuffix))
	return slices.Contains(catalogue.TSIGAlgorithms, alg)
}

// KeyAlgorithms reports each key block, at any scope, whose algorithm
// statement names an algorithm dhcpd cannot sign with (a warning: dhcpd -t
// accepts it and the update fails at runtime). The finding names the key
// and the algorithm, never the secret. A key with no algorithm statement
// is left to dhcpd.
func KeyAlgorithms(m *model.Model) []Finding {
	var out []Finding
	walk(m, func(v *visit) {
		k, ok := v.it.(*model.Key)
		if !ok {
			return
		}
		for _, it := range k.Body {
			p, ok := it.(*model.Param)
			if !ok || p.Name != "algorithm" || len(p.Args) != 1 {
				continue
			}
			alg := strings.Trim(canonical(p.Args[0]), `"`)
			if knownTSIG(alg) {
				continue
			}
			out = append(out, Finding{
				ID: string(CheckKeyAlgorithm) + ":" + v.id, Check: CheckKeyAlgorithm, Severity: Warning, Path: v.path,
				Msg:    fmt.Sprintf("key %q uses algorithm %q, which dhcpd cannot sign DNS updates with (known: %s)", k.Name, alg, strings.Join(catalogue.TSIGAlgorithms, ", ")),
				Source: srcKeyAlgorithm,
			})
		}
	}, func(*visit) {})
	return out
}
