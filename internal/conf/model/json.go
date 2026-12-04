package model

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"unicode"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// The model JSON (architecture §6.3) is the storage format:
//
//	{"model_version": 1, "global": {"comments": [...], "body": [...]}}
//
// Every value held in an interface (an item, a Value, an expression node)
// is an object with a "kind" discriminator. Item and node objects carry
// their fields beside it; a Value that is not a plain struct carries
// "value". Field names are the Go names in snake_case (a node's own Kind
// field becomes "lit_kind"). Nil and zero fields are omitted, empty lists
// are kept, so the encoding round-trips exactly. Expression positions are
// not stored. Decoding is strict: unknown kinds, kinds not allowed at that
// place, unknown fields and bad values are errors, and the errors name
// only the JSON path, never input text.

var kindTypes = map[string]reflect.Type{}
var typeKinds = map[reflect.Type]string{}

func register[T any](kind string) {
	t := reflect.TypeFor[T]()
	kindTypes[kind] = t
	typeKinds[t] = kind
}

func init() {
	// Items and regions.
	register[*Param]("param")
	register[*Permit]("permit")
	register[*Option]("option")
	register[*OptionDefinition]("option-definition")
	register[*OptionSpace]("option-space")
	register[*Range]("range")
	register[*Hardware]("hardware")
	register[*FixedAddress]("fixed-address")
	register[*HostIdentifier]("host-identifier")
	register[*ClassExpr]("class-expr")
	register[*Set]("set")
	register[*Unset]("unset")
	register[*Eval]("eval")
	register[*Log]("log")
	register[*Return]("return")
	register[*Break]("break")
	register[*Add]("add")
	register[*If]("if")
	register[*Switch]("switch")
	register[*Case]("case")
	register[*SwitchDefault]("switch-default")
	register[*On]("on")
	register[*Define]("define")
	register[*Verbatim]("verbatim")
	register[*FreeComment]("free-comment")
	register[*SharedNetwork]("shared-network")
	register[*Subnet]("subnet")
	register[*Pool]("pool")
	register[*Group]("group")
	register[*Host]("host")
	register[*Class]("class")
	register[*Subclass]("subclass")
	register[*Key]("key")
	register[*Zone]("zone")
	register[*FailoverPeer]("failover-peer")
	// Values.
	register[Flag]("flag")
	register[Integer]("integer")
	register[LeaseTime]("lease-time")
	register[Text]("text")
	register[Identifier]("identifier")
	register[Enum]("enum")
	register[Addr]("addr")
	register[HostName]("host-name")
	register[HexData]("hex")
	register[DomainList]("domain-list")
	register[Date]("date")
	register[Secret]("secret")
	// Expression nodes.
	register[*expr.Call]("call")
	register[*expr.Binary]("binary")
	register[*expr.Not]("not")
	register[*expr.Paren]("paren")
	register[*expr.Literal]("literal")
	register[*expr.OptionRef]("option-ref")
	register[*expr.VarRef]("var-ref")
}

// Item JSON. MarshalItem, MarshalItemMasked and UnmarshalItem are the one
// wire format for a single item, region or Value (leg 6's API bodies): the
// same kinded object it has inside a Model. Model's MarshalJSON and
// UnmarshalJSON use the same codec; the region and item types have no
// MarshalJSON of their own, so plain json.Marshal of a *Host is not the
// wire format.

// MarshalItem encodes v, a registered item, region or Value (a *Host, a
// *Param, a Text, ...), as its kinded object. Secrets are kept: this is the
// storage form.
func MarshalItem(v any) ([]byte, error) { return marshalItem(v, false) }

// MarshalItemMasked is MarshalItem with every Secret written as Redacted:
// the form for anything shown.
func MarshalItemMasked(v any) ([]byte, error) { return marshalItem(v, true) }

func marshalItem(v any, mask bool) ([]byte, error) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return nil, fmt.Errorf("model: nil item")
	}
	if err := ValidateItem(v); err != nil {
		return nil, err
	}
	x, err := encoder{mask}.kinded(rv)
	if err != nil {
		return nil, err
	}
	return json.Marshal(x)
}

// UnmarshalItem decodes a kinded object into into, which points at either
// an item interface (*HostItem, *GlobalItem, *Value, ...: any kind allowed
// there) or a registered type (**Host, *Text: exactly that kind).
func UnmarshalItem(raw []byte, into any) error {
	rv := reflect.ValueOf(into)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return fmt.Errorf("model: UnmarshalItem needs a non-nil pointer")
	}
	if err := decodeKinded(raw, rv.Elem(), "item"); err != nil {
		return err
	}
	return ValidateItem(rv.Elem().Interface())
}

// MarshalJSON encodes the model. It refuses a model Validate refuses, so
// storage never holds one UnmarshalJSON cannot read back.
func (m *Model) MarshalJSON() ([]byte, error) { return m.marshal(false) }

func (m *Model) marshal(mask bool) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	g, err := encoder{mask}.encode(reflect.ValueOf(m.Global))
	if err != nil {
		return nil, err
	}
	out := map[string]any{"model_version": m.Version, "global": g}
	if len(m.Profiles) > 0 {
		pr := make(map[string]json.RawMessage, len(m.Profiles))
		for k, v := range m.Profiles {
			pr[k] = json.RawMessage(compactJSON(v))
		}
		out["profiles"] = pr
	}
	return json.Marshal(out)
}

// UnmarshalJSON decodes the model. It refuses a missing or unknown
// model_version, a missing or null global, and anything Validate refuses
// (an absent required member, a missing operand, an expression nested too
// deep, a malformed or repeated group or block ID). A group or block
// without an ID gets one derived from its anchor path.
func (m *Model) UnmarshalJSON(b []byte) error {
	var top map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil {
		return fmt.Errorf("model: not a JSON object")
	}
	var v int
	if raw, ok := top["model_version"]; !ok || json.Unmarshal(raw, &v) != nil || (v < 1 || v > 3) {
		return fmt.Errorf("model: model_version missing or not 1, 2 or 3")
	}
	for k := range top {
		if k != "model_version" && k != "global" && k != "profiles" {
			return fmt.Errorf("model: unexpected top-level key")
		}
	}
	raw, ok := top["global"]
	if !ok {
		return fmt.Errorf("model: expected exactly model_version and global")
	}
	var profiles map[string]json.RawMessage
	if pr, ok := top["profiles"]; ok {
		var objs map[string]json.RawMessage
		if json.Unmarshal(pr, &objs) != nil {
			return fmt.Errorf("model: profiles is not an object")
		}
		for name, val := range objs {
			var o map[string]json.RawMessage
			if json.Unmarshal(val, &o) != nil || o == nil {
				return fmt.Errorf("model: profiles: %s is not an object", name)
			}
		}
		if len(objs) > 0 {
			profiles = objs
		}
	}
	var g *Global
	if err := decode(raw, reflect.ValueOf(&g).Elem(), "global"); err != nil {
		return err
	}
	nm := Model{Version: ModelVersion, Global: g, Profiles: profiles}
	// A model stored before entity ids: old group and block ids are
	// converted, then every entity without an id gets a derived one
	// (mooringid.go).
	if v < 3 {
		nm.convertLegacyIDs()
	}
	nm.fillIDs()
	if err := nm.Validate(); err != nil {
		return err
	}
	*m = nm
	return nil
}

// Masked returns a deep copy of m in which every Secret is Redacted: the
// form for anything shown (API responses, logs, diffs). m is not changed.
func (m *Model) Masked() (*Model, error) {
	b, err := m.marshal(true)
	if err != nil {
		return nil, err
	}
	out := new(Model)
	if err := out.UnmarshalJSON(b); err != nil {
		return nil, err
	}
	return out, nil
}

var (
	secretType = reflect.TypeFor[Secret]()
	posType    = reflect.TypeFor[pos.Pos]()
	byteSlice  = reflect.TypeFor[[]byte]()
	jsonMarsh  = reflect.TypeFor[json.Marshaler]()
	textMarsh  = reflect.TypeFor[encoding.TextMarshaler]()
	jsonUnmar  = reflect.TypeFor[json.Unmarshaler]()
	textUnmar  = reflect.TypeFor[encoding.TextUnmarshaler]()
)

// jsonName is the JSON name of struct field f of a type; kinded types
// rename a field that would clash with the discriminator.
func jsonName(f reflect.StructField, kinded bool) string {
	var b strings.Builder
	for i, r := range f.Name {
		if unicode.IsUpper(r) {
			if i > 0 && !unicode.IsUpper(rune(f.Name[i-1])) {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	n := b.String()
	if kinded && n == "kind" {
		return "lit_kind"
	}
	return n
}

// stored reports whether field f of a struct is part of the encoding.
func stored(f reflect.StructField) bool { return f.IsExported() && f.Type != posType }

// leaf reports whether values of t encode themselves (JSON or text
// marshalers, byte slices and basic kinds).
func leaf(t reflect.Type) bool {
	if t.Implements(jsonMarsh) || t.Implements(textMarsh) || t == byteSlice {
		return true
	}
	switch t.Kind() {
	case reflect.Struct, reflect.Slice, reflect.Pointer, reflect.Interface, reflect.Map:
		return false
	}
	return true
}

// encoder builds the JSON tree; with mask set, every Secret is written as
// Redacted.
type encoder struct{ mask bool }

func (e encoder) encode(v reflect.Value) (any, error) {
	t := v.Type()
	switch {
	case t.Kind() == reflect.Interface:
		if v.IsNil() {
			// Only list elements reach here (nil fields are omitted).
			return nil, fmt.Errorf("model: nil element")
		}
		return e.kinded(v.Elem())
	case leaf(t):
		if e.mask && t == secretType {
			return Redacted, nil
		}
		// encoding/json ignores String methods, so a Secret is stored as is.
		return v.Interface(), nil
	case t.Kind() == reflect.Pointer:
		if v.IsNil() {
			return nil, fmt.Errorf("model: nil element")
		}
		return e.encode(v.Elem())
	case t.Kind() == reflect.Slice:
		if v.IsNil() {
			return nil, nil
		}
		out := make([]any, v.Len())
		for i := range out {
			x, err := e.encode(v.Index(i))
			if err != nil {
				return nil, err
			}
			out[i] = x
		}
		return out, nil
	case t.Kind() == reflect.Struct:
		return e.fields(v, false)
	}
	return nil, fmt.Errorf("model: cannot encode %s", t)
}

func (e encoder) kinded(v reflect.Value) (any, error) {
	kind, ok := typeKinds[v.Type()]
	if !ok {
		return nil, fmt.Errorf("model: unregistered type %s", v.Type())
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, fmt.Errorf("model: nil %s", kind)
		}
		v = v.Elem()
	}
	if v.Kind() == reflect.Struct && !leaf(v.Type()) {
		obj, err := e.fields(v, true)
		if err != nil {
			return nil, err
		}
		obj["kind"] = kind
		return obj, nil
	}
	x, err := e.encode(v)
	if err != nil {
		return nil, err
	}
	return map[string]any{"kind": kind, "value": x}, nil
}

func (e encoder) fields(v reflect.Value, kinded bool) (map[string]any, error) {
	obj := map[string]any{}
	for i := range v.NumField() {
		f := v.Type().Field(i)
		fv := v.Field(i)
		if !stored(f) || fv.IsZero() {
			continue
		}
		x, err := e.encode(fv)
		if err != nil {
			return nil, err
		}
		obj[jsonName(f, kinded)] = x
	}
	return obj, nil
}

func decodeErr(path, msg string) error { return fmt.Errorf("model: %s: %s", path, msg) }

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

func decode(raw json.RawMessage, v reflect.Value, path string) error {
	t := v.Type()
	if isNull(raw) {
		// The encoder never writes null (nil fields are omitted).
		return decodeErr(path, "null not allowed")
	}
	switch {
	case t.Kind() == reflect.Interface:
		return decodeKinded(raw, v, path)
	case reflect.PointerTo(t).Implements(jsonUnmar) || reflect.PointerTo(t).Implements(textUnmar) || leaf(t):
		if json.Unmarshal(raw, v.Addr().Interface()) != nil {
			return decodeErr(path, "invalid value")
		}
		return nil
	case t.Kind() == reflect.Pointer:
		p := reflect.New(t.Elem())
		if err := decode(raw, p.Elem(), path); err != nil {
			return err
		}
		v.Set(p)
		return nil
	case t.Kind() == reflect.Slice:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return decodeErr(path, "expected a list")
		}
		s := reflect.MakeSlice(t, len(items), len(items))
		for i, it := range items {
			if err := decode(it, s.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
				return err
			}
		}
		v.Set(s)
		return nil
	case t.Kind() == reflect.Struct:
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) != nil {
			return decodeErr(path, "expected an object")
		}
		return decodeFields(obj, v, false, path)
	}
	return decodeErr(path, "cannot decode")
}

func decodeKinded(raw json.RawMessage, v reflect.Value, path string) error {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return decodeErr(path, "expected an object with a kind")
	}
	var kind string
	if json.Unmarshal(obj["kind"], &kind) != nil {
		return decodeErr(path, "missing kind")
	}
	t, ok := kindTypes[kind]
	if !ok {
		return decodeErr(path, "unknown kind")
	}
	if want := v.Type(); want.Kind() == reflect.Interface && !t.Implements(want) || want.Kind() != reflect.Interface && t != want {
		return decodeErr(path, "kind not allowed here")
	}
	delete(obj, "kind")
	ptr := t.Kind() == reflect.Pointer
	elem := t
	if ptr {
		elem = t.Elem()
	}
	nv := reflect.New(elem)
	if elem.Kind() == reflect.Struct && !leaf(elem) {
		if err := decodeFields(obj, nv.Elem(), true, path); err != nil {
			return err
		}
	} else {
		val, ok := obj["value"]
		if !ok || len(obj) != 1 {
			return decodeErr(path, "expected exactly a value")
		}
		if err := decode(val, nv.Elem(), path+".value"); err != nil {
			return err
		}
	}
	if ptr {
		v.Set(nv)
	} else {
		v.Set(nv.Elem())
	}
	return nil
}

func decodeFields(obj map[string]json.RawMessage, v reflect.Value, kinded bool, path string) error {
	used := 0
	for i := range v.NumField() {
		f := v.Type().Field(i)
		if !stored(f) {
			continue
		}
		name := jsonName(f, kinded)
		raw, ok := obj[name]
		if !ok {
			continue
		}
		used++
		if err := decode(raw, v.Field(i), path+"."+name); err != nil {
			return err
		}
	}
	if used != len(obj) {
		return decodeErr(path, "unknown field")
	}
	return nil
}
