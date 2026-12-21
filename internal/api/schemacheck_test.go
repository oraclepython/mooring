package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// checkSchema checks v (decoded with json.Decoder.UseNumber) against an
// OpenAPI schema and returns one "path: message" line per violation. It
// handles $ref (#/components/schemas/X, depth limit 50), allOf, oneOf, anyOf,
// type (string or list), nullable, const, enum, pattern, required,
// properties, items and additionalProperties; an unknown property fails
// unless additionalProperties is true or a schema, or the schema names no
// properties at all. Every other keyword that constrains a value (minimum,
// maximum, minLength, maxLength, format, uniqueItems, minItems, ...) is
// ignored.
func checkSchema(doc map[string]any, schema any, v any, path string) []string {
	return checkNode(doc, schema, v, path, true, 0)
}

func schemaMap(doc map[string]any, schema any, depth int) (map[string]any, string) {
	m, ok := schema.(map[string]any)
	if !ok {
		return nil, "schema is not an object"
	}
	for {
		ref, isRef := m["$ref"].(string)
		if !isRef {
			return m, ""
		}
		depth++
		if depth > 50 {
			return nil, "$ref recursion depth over 50"
		}
		name, ok := strings.CutPrefix(ref, "#/components/schemas/")
		if !ok {
			return nil, "unsupported $ref " + ref
		}
		comps, _ := doc["components"].(map[string]any)
		schemas, _ := comps["schemas"].(map[string]any)
		next, ok := schemas[name].(map[string]any)
		if !ok {
			return nil, "unknown $ref " + ref
		}
		m = next
	}
}

// propNames collects the property names of a schema and of its allOf parts.
func propNames(doc map[string]any, schema any, out map[string]bool, depth int) {
	m, msg := schemaMap(doc, schema, depth)
	if msg != "" || depth > 50 {
		return
	}
	if props, ok := m["properties"].(map[string]any); ok {
		for k := range props {
			out[k] = true
		}
	}
	if parts, ok := m["allOf"].([]any); ok {
		for _, p := range parts {
			propNames(doc, p, out, depth+1)
		}
	}
}

func checkNode(doc map[string]any, schema any, v any, path string, strict bool, depth int) []string {
	if depth > 50 {
		return []string{path + ": recursion depth over 50"}
	}
	m, msg := schemaMap(doc, schema, depth)
	if msg != "" {
		return []string{path + ": " + msg}
	}
	if v == nil {
		if nl, _ := m["nullable"].(bool); nl {
			return nil
		}
		if !typeAllowed(m["type"], "null") && m["type"] != nil {
			return []string{path + ": null where type is " + fmt.Sprint(m["type"])}
		}
		if m["type"] == nil && m["allOf"] == nil && m["oneOf"] == nil && m["anyOf"] == nil && m["const"] == nil && m["enum"] == nil {
			return nil
		}
	}
	var out []string
	if t := m["type"]; t != nil && v != nil {
		ok := false
		for _, name := range typeNames(t) {
			if isType(v, name) {
				ok = true
			}
		}
		if !ok {
			return append(out, fmt.Sprintf("%s: want type %v, got %s", path, t, jsonKind(v)))
		}
	}
	if c, has := m["const"]; has && !sameJSON(c, v) {
		out = append(out, fmt.Sprintf("%s: const %v, got %v", path, c, v))
	}
	if e, ok := m["enum"].([]any); ok {
		found := false
		for _, x := range e {
			if sameJSON(x, v) {
				found = true
			}
		}
		if !found {
			out = append(out, fmt.Sprintf("%s: %v not in enum", path, v))
		}
	}
	if s, ok := v.(string); ok {
		if p, ok := m["pattern"].(string); ok {
			re, err := regexp.Compile(p)
			if err != nil {
				out = append(out, path+": bad pattern "+p)
			} else if !re.MatchString(s) {
				out = append(out, fmt.Sprintf("%s: %q does not match pattern %s", path, s, p))
			}
		}
	}
	if parts, ok := m["allOf"].([]any); ok {
		for _, p := range parts {
			out = append(out, checkNode(doc, p, v, path, false, depth+1)...)
		}
	}
	for _, kw := range []string{"oneOf", "anyOf"} {
		alts, ok := m[kw].([]any)
		if !ok {
			continue
		}
		var best []string
		matched := false
		for _, a := range alts {
			r := checkNode(doc, a, v, path, true, depth+1)
			if len(r) == 0 {
				matched = true
				break
			}
			if best == nil || len(r) < len(best) {
				best = r
			}
		}
		if !matched {
			out = append(out, path+": no alternative matches")
			out = append(out, best...)
		}
	}
	switch x := v.(type) {
	case map[string]any:
		out = append(out, checkObject(doc, m, x, path, strict, depth)...)
	case []any:
		if items, ok := m["items"]; ok {
			for i, e := range x {
				out = append(out, checkNode(doc, items, e, fmt.Sprintf("%s[%d]", path, i), true, depth+1)...)
			}
		}
	}
	return out
}

func checkObject(doc map[string]any, m map[string]any, x map[string]any, path string, strict bool, depth int) []string {
	var out []string
	if req, ok := m["required"].([]any); ok {
		for _, r := range req {
			if k, _ := r.(string); k != "" {
				if _, has := x[k]; !has {
					out = append(out, fmt.Sprintf("%s: required property %q missing", path, k))
				}
			}
		}
	}
	props, _ := m["properties"].(map[string]any)
	extra := m["additionalProperties"]
	for _, k := range slices.Sorted(maps.Keys(x)) {
		if sub, ok := props[k]; ok {
			out = append(out, checkNode(doc, sub, x[k], path+"/"+k, true, depth+1)...)
		} else if extra != nil && extra != false && extra != true {
			out = append(out, checkNode(doc, extra, x[k], path+"/"+k, true, depth+1)...)
		}
	}
	if !strict || extra == true {
		return out
	}
	if _, isSchema := extra.(map[string]any); isSchema {
		return out
	}
	names := map[string]bool{}
	propNames(doc, m, names, depth)
	if len(names) == 0 {
		return out
	}
	for _, k := range slices.Sorted(maps.Keys(x)) {
		if !names[k] {
			out = append(out, fmt.Sprintf("%s/%s: property not in the schema", path, k))
		}
	}
	return out
}

func typeNames(t any) []string {
	switch x := t.(type) {
	case string:
		return []string{x}
	case []any:
		var r []string
		for _, e := range x {
			if s, ok := e.(string); ok {
				r = append(r, s)
			}
		}
		return r
	}
	return nil
}

func typeAllowed(t any, name string) bool { return slices.Contains(typeNames(t), name) }

func isType(v any, name string) bool {
	switch name {
	case "object":
		_, ok := v.(map[string]any)
		return ok
	case "array":
		_, ok := v.([]any)
		return ok
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "null":
		return v == nil
	case "number":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		_, err := n.Float64()
		return err == nil
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return false
		}
		f, err := n.Float64()
		return err == nil && f == math.Trunc(f)
	}
	return false
}

func jsonKind(v any) string {
	for _, n := range []string{"object", "array", "string", "boolean", "null", "number"} {
		if isType(v, n) {
			return n
		}
	}
	return fmt.Sprintf("%T", v)
}

// sameJSON compares two decoded JSON values, numbers by value.
func sameJSON(a, b any) bool {
	return reflect.DeepEqual(normJSON(a), normJSON(b))
}

func normJSON(v any) any {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case int:
		return float64(x)
	case []any:
		r := make([]any, len(x))
		for i, e := range x {
			r[i] = normJSON(e)
		}
		return r
	case map[string]any:
		r := make(map[string]any, len(x))
		for k, e := range x {
			r[k] = normJSON(e)
		}
		return r
	}
	return v
}

func TestCheckSchema(t *testing.T) {
	doc := map[string]any{"components": map[string]any{"schemas": map[string]any{
		"Pt":   map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "integer"}}},
		"Loop": map[string]any{"$ref": "#/components/schemas/Loop"},
	}}}
	obj := func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	str := obj("type", "string")
	cases := []struct {
		name   string
		schema any
		json   string
		want   string // "" = passes; else a substring of the violations
	}{
		{"ref ok", obj("$ref", "#/components/schemas/Pt"), `{"x":1}`, ""},
		{"ref bad", obj("$ref", "#/components/schemas/Pt"), `{"x":"a"}`, "/x"},
		{"ref loop", obj("$ref", "#/components/schemas/Loop"), `1`, "depth"},
		{"allOf ok", obj("allOf", []any{obj("$ref", "#/components/schemas/Pt"), obj("type", "object", "properties", obj("y", str))}), `{"x":1,"y":"s"}`, ""},
		{"allOf unknown", obj("allOf", []any{obj("$ref", "#/components/schemas/Pt"), obj("type", "object", "properties", obj("y", str))}), `{"x":1,"z":1}`, "z"},
		{"oneOf ok", obj("oneOf", []any{str, obj("type", "integer")}), `3`, ""},
		{"oneOf bad", obj("oneOf", []any{str, obj("type", "integer")}), `true`, "no alternative matches"},
		{"anyOf ok", obj("anyOf", []any{str, obj("type", "boolean")}), `true`, ""},
		{"anyOf bad", obj("anyOf", []any{str, obj("type", "boolean")}), `[]`, "no alternative matches"},
		{"type string ok", str, `"a"`, ""},
		{"type string bad", str, `1`, "string"},
		{"type integer bad", obj("type", "integer"), `1.5`, "integer"},
		{"type number ok", obj("type", "number"), `1.5`, ""},
		{"type list ok", obj("type", []any{"string", "null"}), `null`, ""},
		{"type list bad", obj("type", []any{"string", "null"}), `1`, "type"},
		{"nullable ok", obj("type", "string", "nullable", true), `null`, ""},
		{"nullable absent", str, `null`, "string"},
		{"array of bool ok", obj("type", "array", "items", obj("type", "boolean")), `[true]`, ""},
		{"array of bool bad", obj("type", "array", "items", obj("type", "boolean")), `[true,1]`, "[1]"},
		{"const ok", obj("const", "a"), `"a"`, ""},
		{"const bad", obj("const", "a"), `"b"`, "const"},
		{"const number ok", obj("const", 2.0), `2`, ""},
		{"enum ok", obj("enum", []any{"a", "b"}), `"b"`, ""},
		{"enum bad", obj("enum", []any{"a", "b"}), `"c"`, "enum"},
		{"pattern ok", obj("type", "string", "pattern", "^a+$"), `"aa"`, ""},
		{"pattern bad", obj("type", "string", "pattern", "^a+$"), `"ab"`, "pattern"},
		{"required ok", obj("type", "object", "required", []any{"a"}, "properties", obj("a", str)), `{"a":"s"}`, ""},
		{"required bad", obj("type", "object", "required", []any{"a"}, "properties", obj("a", str)), `{}`, "required"},
		{"properties bad", obj("type", "object", "properties", obj("a", str)), `{"a":1}`, "/a"},
		{"unknown property", obj("type", "object", "properties", obj("a", str)), `{"a":"s","b":1}`, "b"},
		{"additional false", obj("type", "object", "properties", obj("a", str), "additionalProperties", false), `{"b":1}`, "b"},
		{"additional true", obj("type", "object", "properties", obj("a", str), "additionalProperties", true), `{"b":1}`, ""},
		{"additional schema ok", obj("type", "object", "additionalProperties", str), `{"b":"s"}`, ""},
		{"additional schema bad", obj("type", "object", "additionalProperties", str), `{"b":1}`, "/b"},
		{"no properties free", obj("type", "object"), `{"b":1}`, ""},
		{"ignored keyword", obj("type", "integer", "minimum", 5), `1`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := decodeNumbers(t, c.json)
			got := strings.Join(checkSchema(doc, c.schema, v, ""), "\n")
			if c.want == "" && got != "" {
				t.Errorf("want pass, got %q", got)
			}
			if c.want != "" && !strings.Contains(got, c.want) {
				t.Errorf("want violation containing %q, got %q", c.want, got)
			}
		})
	}
}

func decodeNumbers(t *testing.T, s string) any {
	t.Helper()
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
