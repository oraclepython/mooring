package helperproto

import (
	"strings"
	"testing"
)

func TestMaskSecret(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`secret "abc+/=";`, `secret [REDACTED];`},
		{`  SECRET abc+/==;`, `  secret [REDACTED];`},
		{`key k { algorithm hmac-md5; secret "a\"b"; }`, `key k { algorithm hmac-md5; secret [REDACTED]; }`},
		{"line 4: expecting ;\nsecret \"unterminated\nnext", "line 4: expecting ;\nsecret [REDACTED]\nnext"},
		{"secret\tabc", "secret [REDACTED]"},
		{"secret\nabc;", "secret [REDACTED];"},
		{`Secret: abc`, `secret [REDACTED]`},
		{"no secrets here, Server starting service.", "no secrets here, Server starting service."},
		{"", ""},
	} {
		if got := Mask(tc.in); got != tc.want {
			t.Errorf("Mask(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// Whatever the value looks like, it never survives.
	for _, v := range []string{"abc", "a b", "x;y", "Zm9v", "é€"} {
		for _, form := range []string{`secret "` + v + `";`, "secret " + v + ";"} {
			out := Mask(form)
			if strings.Contains(out, strings.Fields(strings.Split(v, ";")[0])[0]) {
				t.Errorf("Mask(%q) = %q leaks the value", form, out)
			}
		}
	}
}
