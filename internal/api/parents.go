package api

import (
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// Parent moves (leg 7a). A POST or PATCH of a reservation, subnet, shared
// network or group may send "parent": the region it is declared in, in the
// form the views show (model.ParentLabel): "global",
// "shared-network:NAME", "subnet:NETWORK_PREFIX" or "group:ID-OR-NAME".
// Each kind takes the regions allowedParents lists; a parent equal to the
// current one is a no-op whatever the kind, so a GET body's parent can be
// sent back. A move keeps the item's identity (a host stays at
// /v1/reservations/{host}); its place in the new region is after the last
// item of its own kind there, else at the end (at the top level, the
// item's usual placement). Moving an item into itself or a region inside it
// is refused.

// codeInvalidParent is the error code of a parent the item cannot have.
const codeInvalidParent = "invalid_parent"

// parentRef is a parsed parent field: kind is "global", "shared-network",
// "subnet" or "group"; key is the name, canonical subnet key or group ID.
type parentRef struct {
	kind, key string
}

// String is the parent in its request form.
func (p parentRef) String() string {
	if p.kind == "global" {
		return "global"
	}
	return p.kind + ":" + p.key
}

// parseParent runs L1 on a parent field (nil when not sent): its form, not
// whether the item may have that parent (allowedParents, at edit time).
func parseParent(raw json.RawMessage) (*parentRef, validate.Errors) {
	if raw == nil {
		return nil, nil
	}
	bad := validate.Errors{{Path: "parent", Code: "invalid_value",
		Message: `parent must be "global", "shared-network:NAME", "subnet:NETWORK_PREFIX" or "group:ID-OR-NAME"`}}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil, bad
	}
	if s == "global" {
		return &parentRef{kind: "global"}, nil
	}
	kind, key, ok := strings.Cut(s, ":")
	if !ok || key == "" {
		return nil, bad
	}
	switch kind {
	case "shared-network", "group":
	case "subnet":
		if _, _, ok := parseSubnetKey(key); !ok {
			return nil, bad
		}
		key = canonKey(key)
	default:
		return nil, bad
	}
	return &parentRef{kind: kind, key: key}, nil
}

// viewParent is the parent field of a view of it, an item walkRegions
// found under the region path path: model.ParentLabel of its region, or
// "path:<model path>" (the comment anchors' form) when that region is a
// conditional or one of its branches. The path form is read-only and
// unambiguous; parseParent refuses it. Leg 7b replaces it.
func viewParent(m *model.Model, it any, path string) string {
	switch r := model.ParentOf(m, it).(type) {
	case *model.Global, *model.SharedNetwork, *model.Subnet, *model.Group, nil:
		return model.ParentLabel(r)
	}
	return "path:" + path
}

// allowedParents are the parent kinds each item kind may be moved or
// created into (besides its current parent, always accepted).
var allowedParents = map[reflect.Type][]string{
	reflect.TypeFor[*model.Host]():          {"global", "subnet", "group"},
	reflect.TypeFor[*model.Subnet]():        {"global", "shared-network", "group"},
	reflect.TypeFor[*model.SharedNetwork](): {"global", "group"},
	reflect.TypeFor[*model.Group]():         {"global", "shared-network", "subnet", "group"},
}

// allowed refuses parent p for item it with a 422.
func allowed(it any, p parentRef) error {
	if slices.Contains(allowedParents[reflect.TypeOf(it)], p.kind) {
		return nil
	}
	return invalidParent("a " + strings.ToLower(kindName(it)) + " cannot be placed in a " + strings.ReplaceAll(p.kind, "-", " ") + " through the API")
}

// unknownParent is the 422 for a parent that names no region of the model.
func unknownParent(p parentRef) error {
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "parent", Code: "unknown_parent",
		Message: "no " + strings.ReplaceAll(p.kind, "-", " ") + " of this name is declared"}}}
}

// invalidParent is the 422 for a region that cannot hold the item.
func invalidParent(msg string) error {
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "parent", Code: codeInvalidParent, Message: msg}}}
}

// region returns the region p names in m: *model.Global,
// *model.SharedNetwork or *model.Group.
func (p parentRef) region(m *model.Model) (any, error) {
	switch p.kind {
	case "shared-network":
		sa, err := findSharedNet(m, p.key)
		if isNotFound(err) {
			return nil, unknownParent(p)
		}
		return sa.sn, err
	case "group":
		ga, err := findGroup(m, p.key)
		if isNotFound(err) {
			return nil, unknownParent(p)
		}
		return ga.group, err
	case "subnet":
		sa, err := findSubnet(m, p.key)
		if isNotFound(err) {
			return nil, unknownParent(p)
		}
		return sa.subnet, err
	}
	return m.Global, nil
}

// parentRegion is the region p names in m for the new item it, the top
// level when p is nil; a parent the kind may not have is a 422.
func parentRegion(m *model.Model, p *parentRef, it any) (any, error) {
	if p == nil {
		return m.Global, nil
	}
	if err := allowed(it, *p); err != nil {
		return nil, err
	}
	r, err := p.region(m)
	if err != nil {
		return nil, err
	}
	return r, nestedNetwork(m, it, r)
}

// nestedNetwork refuses (422) placing it in region r when that makes a
// subnet or shared network whose nearest enclosing region past its groups
// (and conditionals) is a subnet or shared network: a subnet or shared
// network placed in a group so enclosed, or a group holding one placed in
// such a region or group. dhcpd -t accepts these nestings but treats them
// specially, so the API does not build them.
func nestedNetwork(m *model.Model, it, r any) error {
	switch n := it.(type) {
	case *model.Subnet, *model.SharedNetwork:
		if _, ok := r.(*model.Group); !ok {
			return nil
		}
	case *model.Group:
		if !holdsNetwork(n) {
			return nil
		}
	default:
		return nil
	}
	for x := r; x != nil; x = model.ParentOf(m, x) {
		switch x.(type) {
		case *model.Global:
			return nil
		case *model.Subnet, *model.SharedNetwork:
			return invalidParent("a " + strings.ToLower(kindName(it)) + " cannot be placed where a subnet or shared network " +
				"would be enclosed by a " + strings.ToLower(kindName(x)) + " through a group: dhcpd treats that nesting specially")
		}
	}
	return nil
}

// holdsNetwork reports whether a subnet or shared network is declared at
// any depth inside region r.
func holdsNetwork(r any) bool {
	b := bodyOf(r)
	for i := range b.Len() {
		switch n := b.Index(i).Interface().(type) {
		case *model.Subnet, *model.SharedNetwork:
			return true
		case *model.Group:
			if holdsNetwork(n) {
				return true
			}
		}
	}
	return false
}

// bodyOf is the Body field of region r.
func bodyOf(r any) reflect.Value { return reflect.ValueOf(r).Elem().FieldByName("Body") }

// holds reports whether region r's own Body holds it.
func holds(r, it any) bool {
	b := bodyOf(r)
	for i := range b.Len() {
		if b.Index(i).Interface() == it {
			return true
		}
	}
	return false
}

// inside reports whether target is root or a region at any depth inside it.
func inside(root, target any) bool {
	if root == target {
		return true
	}
	b := reflect.ValueOf(root).Elem().FieldByName("Body")
	if !b.IsValid() {
		return false
	}
	for i := range b.Len() {
		it := b.Index(i).Elem()
		if it.Kind() == reflect.Pointer && it.Elem().Kind() == reflect.Struct && inside(it.Interface(), target) {
			return true
		}
	}
	return false
}

// placeIn inserts it into region r: at the top level by the item's usual
// placement, elsewhere after the last item of its own type, else at the
// end. A region that cannot hold the item is a 422.
func placeIn(r, it any) error {
	if g, ok := r.(*model.Global); ok {
		switch n := it.(type) {
		case *model.Host:
			placeHost(g, n)
			return nil
		case *model.Subnet:
			placeSubnet(g, n)
			return nil
		case *model.SharedNetwork:
			placeSharedNet(g, n)
			return nil
		}
	}
	b := bodyOf(r)
	v := reflect.ValueOf(it)
	if !v.Type().Implements(b.Type().Elem()) {
		return invalidParent("a " + strings.ToLower(kindName(it)) + " cannot be declared in a " + strings.ToLower(kindName(r)))
	}
	at := b.Len()
	for i := range b.Len() {
		if b.Index(i).Elem().Type() == v.Type() {
			at = i + 1
		}
	}
	n := b.Len()
	b.Set(reflect.Append(b, reflect.Zero(b.Type().Elem())))
	reflect.Copy(b.Slice(at+1, n+1), b.Slice(at, n))
	b.Index(at).Set(v)
	return nil
}

// moveTo moves it, item i of the region Body body, into the region p
// names, unless that region already holds it. A target inside it (or it
// itself), or one nestedNetwork refuses, is a 422.
func moveTo(m *model.Model, it any, body reflect.Value, i int, p parentRef) error {
	r, err := p.region(m)
	if err != nil {
		return err
	}
	if holds(r, it) {
		return nil
	}
	if err := allowed(it, p); err != nil {
		return err
	}
	if inside(it, r) {
		return invalidParent("an item cannot be moved into itself or into a region inside it")
	}
	if !reflect.TypeOf(it).Implements(bodyOf(r).Type().Elem()) {
		return invalidParent("a " + strings.ToLower(kindName(it)) + " cannot be declared in a " + strings.ToLower(kindName(r)))
	}
	if err := nestedNetwork(m, it, r); err != nil {
		return err
	}
	removeAt(body, i)
	return placeIn(r, it)
}
