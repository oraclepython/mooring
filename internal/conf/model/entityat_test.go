package model

import "testing"

// TestEntityAt: the deepest entity whose path is the finding's path or a
// prefix of it followed by "/"; none for a path outside every entity.
func TestEntityAt(t *testing.T) {
	m := &Model{Version: ModelVersion, Global: &Global{Body: []GlobalItem{
		&Host{Name: "a", ID: "host=aaaa", Body: []HostItem{&FixedAddress{}}},
		&Host{Name: "ab", ID: "host=bbbb"},
		&Param{Name: "x"},
	}}}
	for _, tc := range []struct {
		path, id string
		ok       bool
	}{
		{"Global/Host(a)#0", "host=aaaa", true},
		{"Global/Host(a)#0/FixedAddress#0", "host=aaaa", true},
		{"Global/Host(ab)#0", "host=bbbb", true},
		{"Global/Host(a)#1", "", false},
		{"Global/Param(x)#0", "", false},
		{"Global", "", false},
		{"", "", false},
	} {
		id, ok := EntityAt(m, tc.path)
		if id != tc.id || ok != tc.ok {
			t.Errorf("%q: %q %v, want %q %v", tc.path, id, ok, tc.id, tc.ok)
		}
	}
}
