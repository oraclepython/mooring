package model

import (
	"fmt"
	"reflect"
	"strings"
)

// AnchoredComment is one comment with the place it is anchored at: Path is
// the chain of regions and items from the file root down to the comment's
// holder, "/"-separated, each element the Go type name, the holder's
// identity key in parentheses when it has one (Name, Network, Keyword) and
// "#n" for its ordinal among earlier siblings of the same type and key.
// A comment's Path does not depend on the order of the holder's siblings of
// other types, so it survives a render and re-import, and a semantic diff
// can compare it across two models.
type AnchoredComment struct {
	Path string
	Comment
}

// CommentAnchors returns every comment of m with its anchor, in model
// order. FreeComment lines are included, with kind Free, one per line.
func CommentAnchors(m *Model) []AnchoredComment {
	var out []AnchoredComment
	if m != nil && m.Global != nil {
		anchorsOf(reflect.ValueOf(m.Global), "Global", &out)
	}
	return out
}

// anchorsOf collects the comments of the struct pointed to by v, whose path
// is path, and of the items below it.
func anchorsOf(v reflect.Value, path string, out *[]AnchoredComment) {
	v = reflect.Indirect(v)
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return
	}
	if fc, ok := v.Interface().(FreeComment); ok {
		for _, l := range fc.Lines {
			*out = append(*out, AnchoredComment{path, Comment{Text: l, Kind: Free}})
		}
		return
	}
	if f := v.FieldByName("Comments"); f.IsValid() {
		for _, c := range f.Interface().([]Comment) {
			*out = append(*out, AnchoredComment{path, c})
		}
	}
	if f := v.FieldByName("Body"); f.IsValid() {
		seen := map[string]int{}
		for i := range f.Len() {
			it := f.Index(i).Elem()
			seg := segment(it)
			n := seen[seg]
			seen[seg]++
			anchorsOf(it, fmt.Sprintf("%s/%s#%d", path, seg, n), out)
		}
	}
	if f := v.FieldByName("Elsifs"); f.IsValid() {
		for i := range f.Len() {
			anchorsOf(f.Index(i), fmt.Sprintf("%s/Elsif#%d", path, i), out)
		}
	}
	if f := v.FieldByName("Else"); f.IsValid() {
		anchorsOf(f, path+"/Else", out)
	}
}

// segment names an item for a path: its type and identity key. An item
// with a Space field outside the dhcp space (an option, option definition
// or host-identifier) has its name qualified by the space.
func segment(it reflect.Value) string {
	t := reflect.Indirect(it)
	name := t.Type().Name()
	var key []string
	for _, f := range []string{"Name", "Keyword", "Network", "Netmask"} {
		if fv := t.FieldByName(f); fv.IsValid() {
			if s := fmt.Sprint(fv.Interface()); s != "" && s != "invalid IP" {
				if sp := t.FieldByName("Space"); f == "Name" && sp.IsValid() && sp.String() != "" && sp.String() != "dhcp" {
					s = sp.String() + "." + s // a non-dhcp option: keep the space so keys can't collide
				}
				key = append(key, s)
			}
		}
	}
	if len(key) == 0 {
		return name
	}
	return name + "(" + strings.Join(key, " ") + ")"
}

// Segment returns the path segment that CommentAnchors uses for the region
// or item v (a pointer to a model struct): its Go type name and, when it has
// one, its identity key in parentheses. The "#n" ordinal is the caller's.
func Segment(v any) string { return segment(reflect.ValueOf(v)) }
