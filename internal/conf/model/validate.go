package model

import (
	"fmt"
	"reflect"

	"github.com/oraclepython/mooring/internal/conf/expr"
)

// required lists, per type, the fields a well formed item must set: a
// model decoded from JSON or built by hand without them cannot be rendered.
// Every other field may be zero.
var required = map[reflect.Type][]string{
	reflect.TypeFor[Param]():            {"Name"},
	reflect.TypeFor[Permit]():           {"Keyword"},
	reflect.TypeFor[Option]():           {"Op", "Name"},
	reflect.TypeFor[OptionDefinition](): {"Name", "Format"},
	reflect.TypeFor[OptionSpace]():      {"Name"},
	reflect.TypeFor[Range]():            {"Low"},
	reflect.TypeFor[Hardware]():         {"MAC"},
	reflect.TypeFor[FixedAddress]():     {"Addrs"},
	reflect.TypeFor[HostIdentifier]():   {"Name"},
	reflect.TypeFor[ClassExpr]():        {"Keyword", "Expr"},
	reflect.TypeFor[Set]():              {"Name", "Expr"},
	reflect.TypeFor[Unset]():            {"Name"},
	reflect.TypeFor[Eval]():             {"Expr"},
	reflect.TypeFor[Log]():              {"Expr"},
	reflect.TypeFor[Return]():           {"Expr"},
	reflect.TypeFor[Add]():              {"Class"},
	reflect.TypeFor[Verbatim]():         {"Words"},
	reflect.TypeFor[SharedNetwork]():    {"Name"},
	reflect.TypeFor[Subnet]():           {"Network", "Netmask"},
	reflect.TypeFor[Host]():             {"Name"},
	reflect.TypeFor[Class]():            {"Keyword", "Name"},
	reflect.TypeFor[Subclass]():         {"Class", "Data"},
	reflect.TypeFor[Key]():              {"Name"},
	reflect.TypeFor[Zone]():             {"Name"},
	reflect.TypeFor[FailoverPeer]():     {"Name"},
	reflect.TypeFor[If]():               {"Cond"},
	reflect.TypeFor[Elsif]():            {"Cond"},
	reflect.TypeFor[Switch]():           {"Expr"},
	reflect.TypeFor[Case]():             {"Value"},
	reflect.TypeFor[On]():               {"Events"},
	reflect.TypeFor[Define]():           {"Name"},
}

var (
	addrValue = reflect.TypeFor[Addr]()
)

// Validate reports whether m is well formed enough to render, compare and
// store: the version is ModelVersion, the global region is present, every
// item, value and expression operand is present (no nil or typed-nil
// element), each type's required fields are set, every Addr value is valid and
// every expression is within expr.MaxDepth, and every group ID is well
// formed and unique (an empty one is allowed). It says nothing about what
// dhcpd accepts: SelfCheck does. UnmarshalJSON, Render and equiv.Diff call it.
func (m *Model) Validate() error {
	if m == nil {
		return fmt.Errorf("model: nil model")
	}
	if m.Version != ModelVersion {
		return fmt.Errorf("model: version %d is not %d", m.Version, ModelVersion)
	}
	if m.Global == nil {
		return fmt.Errorf("model: no global region")
	}
	if err := check(reflect.ValueOf(m.Global), "global"); err != nil {
		return err
	}
	return checkIDs(m)
}

// ValidateItem is Validate for one registered item, region or Value (what
// UnmarshalItem decodes).
func ValidateItem(v any) error {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return fmt.Errorf("model: item: missing")
	}
	return check(rv, "item")
}

func check(v reflect.Value, path string) error {
	missing := func() error { return fmt.Errorf("model: %s: missing", path) }
	t := v.Type()
	switch {
	case t.Kind() == reflect.Interface:
		if v.IsNil() {
			return missing()
		}
		if n, ok := v.Interface().(expr.Node); ok {
			if err := expr.Validate(n); err != nil {
				return fmt.Errorf("model: %s: %w", path, err)
			}
			return nil
		}
		return check(v.Elem(), path)
	case t == addrValue:
		if !v.Interface().(Addr).IP.IsValid() {
			return fmt.Errorf("model: %s: invalid address", path)
		}
		return nil
	case leaf(t):
		return nil
	case t.Kind() == reflect.Pointer:
		if v.IsNil() {
			return missing()
		}
		return check(v.Elem(), path)
	case t.Kind() == reflect.Slice:
		for i := range v.Len() {
			if err := check(v.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		return nil
	case t.Kind() == reflect.Struct:
		if p, ok := v.Interface().(Param); ok && p.Expr != nil && len(p.Args) > 0 {
			return fmt.Errorf("model: %s: arguments and expression both set", path)
		}
		for _, name := range required[t] {
			if v.FieldByName(name).IsZero() {
				return fmt.Errorf("model: %s: %s missing", path, jsonFieldName(t, name))
			}
		}
		for i := range v.NumField() {
			f := t.Field(i)
			fv := v.Field(i)
			if !stored(f) {
				continue
			}
			// Optional pointers and interfaces (If.Else, Option.Expr) may
			// be absent; a present one must be well formed.
			if (fv.Kind() == reflect.Pointer || fv.Kind() == reflect.Interface) && fv.IsNil() {
				continue
			}
			if err := check(fv, path+"."+jsonFieldName(t, f.Name)); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("model: %s: unexpected %s", path, t)
}

func jsonFieldName(t reflect.Type, name string) string {
	f, _ := t.FieldByName(name)
	_, kinded := typeKinds[reflect.PointerTo(t)]
	return jsonName(f, kinded)
}
