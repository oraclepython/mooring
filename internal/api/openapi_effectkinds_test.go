package api

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestOpenAPIEffectKinds checks that the Effect.kind enum of the spec and the
// EffectKind constants of internal/draft are the same set.
func TestOpenAPIEffectKinds(t *testing.T) {
	var doc struct {
		Components struct {
			Schemas map[string]json.RawMessage `json:"schemas"`
		} `json:"components"`
	}
	var effect struct {
		Properties struct {
			Kind struct {
				Enum []string `json:"enum"`
			} `json:"kind"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(openAPISpec, &doc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(doc.Components.Schemas["Effect"], &effect); err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob("../draft/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			v, ok := n.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if id, ok := v.Type.(*ast.Ident); !ok || id.Name != "EffectKind" {
				return true
			}
			for _, x := range v.Values {
				lit, ok := x.(*ast.BasicLit)
				if !ok {
					t.Errorf("%s: kind is not a literal", fset.Position(x.Pos()))
					continue
				}
				s, _ := strconv.Unquote(lit.Value)
				kinds = append(kinds, s)
			}
			return true
		})
	}
	enum := slices.Clone(effect.Properties.Kind.Enum)
	slices.Sort(enum)
	slices.Sort(kinds)
	if len(kinds) == 0 || !slices.Equal(enum, kinds) {
		t.Errorf("spec enum %q, draft constants %q", enum, kinds)
	}
}
