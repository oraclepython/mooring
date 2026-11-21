package draft

import (
	"maps"
	"testing"

	"github.com/oraclepython/mooring/internal/store"
)

func TestComposeRenames(t *testing.T) {
	chs := []store.Change{{Renames: map[string]string{"a": "b", "x": "y"}}, {}, {Renames: map[string]string{"b": "c", "y": "x"}}, {Renames: map[string]string{"n": "m"}}}
	if got, want := ComposeRenames(chs), map[string]string{"a": "c", "n": "m"}; !maps.Equal(got, want) {
		t.Errorf("ComposeRenames = %v, want %v", got, want)
	}
}
