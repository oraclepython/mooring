package validate

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

func TestRefuseMaskedNested(t *testing.T) {
	g := &model.Global{Body: []model.GlobalItem{
		&model.Param{Name: "x", Args: []model.Value{model.Text("a")}},
		&model.Group{Name: "g", Body: []model.GroupItem{
			&model.Param{Name: "y"},
			&model.Key{Name: "k", Body: []model.KeyItem{
				&model.Param{Name: "secret", Args: []model.Value{model.Secret(model.Redacted)}},
			}},
		}},
	}}
	errs := RefuseMasked("body", g)
	if len(errs) != 1 || errs[0].Path != "body.body[1].body[1].body[0].secret" || errs[0].Code != CodeMaskedSecret {
		t.Fatalf("errs = %+v", errs)
	}
	if strings.Contains(errs.Error(), model.Redacted) {
		t.Errorf("message echoes the masked value: %q", errs.Error())
	}
}

func TestRefuseMaskedClean(t *testing.T) {
	real := &model.Param{Name: "secret", Args: []model.Value{model.Secret("c2VjcmV0")}}
	if errs := RefuseMasked("body", real); errs != nil {
		t.Errorf("real secret refused: %+v", errs)
	}
	if errs := RefuseMasked("body", nil); errs != nil {
		t.Errorf("nil refused: %+v", errs)
	}
	var np *model.Param
	if errs := RefuseMasked("body", np); errs != nil {
		t.Errorf("nil pointer refused: %+v", errs)
	}
}

func TestRefuseMaskedSliceAndMany(t *testing.T) {
	items := []model.GlobalItem{
		&model.Param{Name: "secret", Args: []model.Value{model.Secret("real")}},
		&model.Param{Name: "secret", Args: []model.Value{model.Secret(model.Redacted)}},
		&model.Param{Name: "secret", Args: []model.Value{model.Text("a"), model.Secret(model.Redacted)}},
	}
	errs := RefuseMasked("items", items)
	if len(errs) != 2 || errs[0].Path != "items[1].secret" || errs[1].Path != "items[2].secret[1]" {
		t.Fatalf("errs = %+v", errs)
	}
}

func TestRefuseMaskedAnyString(t *testing.T) {
	p := &model.Param{Name: "x", Args: []model.Value{model.Text(model.Redacted)}}
	if errs := RefuseMasked("b", p); len(errs) != 1 || errs[0].Path != "b.x" {
		t.Errorf("Text: %+v", errs)
	}
	vs := []model.Value{model.Text("a"), model.Secret(model.Redacted)}
	if errs := RefuseMasked("v", vs); len(errs) != 1 || errs[0].Path != "v[1]" {
		t.Errorf("bare Secret: %+v", errs)
	}
	if errs := RefuseMasked("h", &model.Host{Name: model.Redacted}); len(errs) != 1 || errs[0].Path != "h.name" {
		t.Errorf("plain string: %+v", errs)
	}
}
