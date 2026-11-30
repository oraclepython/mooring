package equiv

import (
	"reflect"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// TestMooringOnlyByType: only Group.ID is ignored, not every field named ID.
func TestMooringOnlyByType(t *testing.T) {
	if !mooringField(reflect.TypeFor[model.Group](), "ID") {
		t.Error("Group.ID not ignored")
	}
	if mooringField(reflect.TypeFor[model.Host](), "ID") || mooringField(reflect.TypeFor[model.Group](), "Name") {
		t.Error("ignores more than Group.ID")
	}
}
