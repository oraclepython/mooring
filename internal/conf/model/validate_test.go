package model_test

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"

	_ "github.com/oraclepython/mooring/internal/conf/semantic" // registers the Analyzer model.FromFile needs
)

// TestUnmarshalRefusesAbsentOperand: a decoded binary expression without
// its left operand is refused, not stored for Render to trip over.
func TestUnmarshalRefusesAbsentOperand(t *testing.T) {
	m, _, err := model.FromFile("if option host-name = \"a\" {\n\toption domain-name \"x\";\n}\n")
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	const l = `"l":{"kind":"option-ref","name":"host-name"},`
	if !strings.Contains(string(b), l) {
		t.Fatalf("fixture JSON lacks %s", l)
	}
	var m2 model.Model
	if err := m2.UnmarshalJSON([]byte(strings.Replace(string(b), l, "", 1))); err == nil {
		t.Error("absent \"l\" accepted")
	}
	// An absent required member of an item.
	var it model.GlobalItem
	if err := model.UnmarshalItem([]byte(`{"kind":"param","args":[]}`), &it); err == nil {
		t.Error("param without name accepted")
	}
	if err := model.UnmarshalItem([]byte(`{"kind":"eval"}`), &it); err == nil {
		t.Error("eval without expr accepted")
	}
}

func TestMarshalRefusesNilElements(t *testing.T) {
	for name, m := range map[string]*model.Model{
		"nil interface item": {Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{nil}}},
		"typed nil item":     {Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{(*model.Param)(nil)}}},
		"nil value":          {Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{&model.Param{Name: "x", Args: []model.Value{nil}}}}},
		"nil paren operand": {Version: model.ModelVersion, Global: &model.Global{Body: []model.GlobalItem{
			&model.If{Cond: &expr.Paren{}}}}},
	} {
		if _, err := m.MarshalJSON(); err == nil {
			t.Errorf("%s: marshalled", name)
		}
		if err := m.Validate(); err == nil {
			t.Errorf("%s: validated", name)
		}
	}
}
