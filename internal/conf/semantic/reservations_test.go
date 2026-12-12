package semantic

import (
	"reflect"
	"testing"
)

func TestReservations(t *testing.T) {
	src := "host a { hardware ethernet 00:11:22:33:44:AA; fixed-address 10.0.0.5; }\n" +
		"host b { option dhcp-client-identifier \"abc\"; fixed-address 10.0.0.6, 10.0.0.7; }\n" +
		"host c { hardware ethernet 00:11:22:33:44:CC; fixed-address c.example.net; }\n" +
		"group { host d { hardware ethernet 00:11:22:33:44:DD; fixed-address 10.0.0.8; } }\n"
	m := load(t, src)
	got := Reservations(m)
	if len(got) != 4 {
		t.Fatalf("%+v", got)
	}
	f := facts(m)
	for i, r := range got {
		if r.ID != f[i].h.ID || r.ID == "" {
			t.Fatalf("id %d: %q", i, r.ID)
		}
	}
	want := []Reservation{
		{Name: "a", MAC: "00:11:22:33:44:aa", Addresses: []string{"10.0.0.5"}},
		{Name: "b", ClientID: true, Addresses: []string{"10.0.0.6", "10.0.0.7"}},
		{Name: "c", MAC: "00:11:22:33:44:cc"},
		{Name: "d", MAC: "00:11:22:33:44:dd", Addresses: []string{"10.0.0.8"}},
	}
	for i := range want {
		got[i].ID = ""
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("%d: got %+v want %+v", i, got[i], want[i])
		}
	}
}
