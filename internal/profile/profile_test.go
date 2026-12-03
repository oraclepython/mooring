package profile

import (
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

type stub struct{ name string }

func (s stub) Name() string                                      { return s.name }
func (stub) Check(*model.Model) ([]model.SemanticFinding, error) { return nil, nil }
func (stub) Effects(_, _ *model.Model) []Effect                  { return nil }
func (stub) Writes() []Write                                     { return nil }
func (stub) Reads() []Read                                       { return nil }

func TestRegistry(t *testing.T) {
	Register(stub{"reg-test"})
	if p, ok := Lookup("reg-test"); !ok || p.Name() != "reg-test" {
		t.Fatalf("Lookup = %v, %v", p, ok)
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("unknown name found")
	}
	defer func() {
		if recover() == nil {
			t.Error("duplicate Register did not panic")
		}
	}()
	Register(stub{"reg-test"})
}
