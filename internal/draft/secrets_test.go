package draft

import (
	"slices"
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
