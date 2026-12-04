package equiv

import (
	"reflect"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// TestMooringOnlyByType: the ID of an entity is ignored, not every field
// named ID, and no other field of an entity.
func TestMooringOnlyByType(t *testing.T) {
	for _, it := range []any{model.Group{}, model.Host{}, model.Subnet{}, model.OptionDefinition{}} {
		if !mooringField(reflect.TypeOf(it), "ID") {
			t.Errorf("%T.ID not ignored", it)
		}
	}
	if mooringField(reflect.TypeFor[model.Param](), "ID") || mooringField(reflect.TypeFor[model.Group](), "Name") {
		t.Error("ignores more than an entity's ID")
	}
}
