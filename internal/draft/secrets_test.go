package draft

import (
	"slices"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func keyModel(t *testing.T, secret string) *model.Model {
	t.Helper()
	m, _, err := model.FromFile("key k { algorithm hmac-sha256; secret " + secret + "; }\n")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestSecretChanges(t *testing.T) {
	a, b := keyModel(t, "QUFBQQ=="), keyModel(t, "QkJCQg==")
	if got := SecretChanges(a, a); len(got) != 0 {
		t.Fatalf("same: %v", got)
	}
	want := []string{"Global/Key(k)#0/secret"}
	if got := SecretChanges(a, b); !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// TestSecretChangesAnyDepth: a key declared inside a group (and inside an
// if branch) is compared too, at its anchor path.
func TestSecretChangesAnyDepth(t *testing.T) {
	src := func(s string) *model.Model {
		t.Helper()
		m, _, err := model.FromFile("group {\n\tkey g { algorithm hmac-sha256; secret " + s + "; }\n}\n" +
			"if option host-name = \"a\" {\n\tkey i { algorithm hmac-sha256; secret " + s + "; }\n}\n")
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	a, b := src("QUFBQQ=="), src("QkJCQg==")
	want := []string{"Global/Group#0/Key(g)#0/secret", "Global/If#0/Key(i)#0/secret"}
	if got := SecretChanges(a, b); !slices.Equal(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
	effs := SecretEffects(a, b)
	if len(effs) != 2 || effs[0].Kind != EffectSecretChanged || effs[0].Subject != want[0] || effs[0].Key != "secret" || effs[0].Old != "" || effs[0].New != "" {
		t.Fatalf("effects %+v", effs)
	}
}

// TestSecretChangesPairByName (leg-7a Review Focus 4): key secrets pair by
// folded key name, not by region path, so a group added or removed above
// a grouped key in the same draft as its rotation still gives exactly one
// secret-changed, named by the key's path in head; with no rotation, none.
func TestSecretChangesPairByName(t *testing.T) {
	src := func(above bool, name, s string) *model.Model {
		t.Helper()
		var b strings.Builder
		if above {
			b.WriteString("group {\n\tdefault-lease-time 600;\n}\n")
		}
		b.WriteString("group {\n\tkey " + name + " { algorithm hmac-sha256; secret " + s + "; }\n}\n")
		m, _, err := model.FromFile(b.String())
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for _, tc := range []struct {
		name       string
		base, head *model.Model
		want       []string
	}{
		{"group added above", src(false, "k", "QUFBQQ=="), src(true, "K", "QkJCQg=="), []string{"Global/Group#1/Key(K)#0/secret"}},
		{"group removed above", src(true, "k", "QUFBQQ=="), src(false, "k", "QkJCQg=="), []string{"Global/Group#0/Key(k)#0/secret"}},
		{"shift without rotation", src(false, "k", "QUFBQQ=="), src(true, "k", "QUFBQQ=="), nil},
	} {
		if got := SecretChanges(tc.base, tc.head); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
		if effs := SecretEffects(tc.base, tc.head); len(effs) != len(tc.want) {
			t.Errorf("%s: effects %+v", tc.name, effs)
		}
	}
}
