package cst

import "testing"

func TestOnlyHashes(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
	}{{"#", true}, {"###  ", true}, {"# a", false}, {"", true}} {
		if got := OnlyHashes(tc.in); got != tc.want {
			t.Errorf("OnlyHashes(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
