package model_test

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestMarkerText(t *testing.T) {
	id := "host=01a24152-7c3e-7a10-9f2b-5d8e1c0a4b77"
	if got := model.MarkerLine(id); got != "# mooring-id: "+id {
		t.Errorf("MarkerLine = %q", got)
	}
	for in, want := range map[string]string{"# mooring-id: " + id: id, "#mooring-id:" + id + "  ": id} {
		if got, ok := model.MarkerID(in); !ok || got != want {
			t.Errorf("MarkerID(%q) = %q, %v", in, got, ok)
		}
	}
	for _, in := range []string{"# note", "# mooring-id:", "# mooring-id: a b", "x # mooring-id: a"} {
		if _, ok := model.MarkerID(in); ok {
			t.Errorf("MarkerID(%q) accepted", in)
		}
	}
}
