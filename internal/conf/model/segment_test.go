package model

import "testing"

// Options of a non-dhcp space carry the space in their path segment, so
// agent.circuit-id and a dhcp option of the same name get distinct keys;
// dhcp options stay bare.
func TestSegmentOptionSpace(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{&Option{Space: "dhcp", Name: "routers"}, "Option(routers)"},
		{&Option{Space: "agent", Name: "circuit-id"}, "Option(agent.circuit-id)"},
		{&OptionDefinition{Space: "local", Name: "x"}, "OptionDefinition(local.x)"},
		{&Param{Name: "min-secs"}, "Param(min-secs)"},
	} {
		if got := Segment(c.v); got != c.want {
			t.Errorf("Segment = %q, want %q", got, c.want)
		}
	}
}
