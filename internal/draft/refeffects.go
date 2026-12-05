package draft

import (
	"reflect"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// EffectReference: a structural reference follows a renamed key, class or
// failover peer (a zone's key, an omapi-key, a subclass's class, a pool's
// permit or failover peer). Effect's Key says which, Old and New are the
// names.
const EffectReference EffectKind = "reference"

// named is a key, class or failover peer: its kind and name.
type named struct {
	kind string // "key", "class" or "failover peer"
	name string
}

// namedEntities are the keys, classes and failover peers of m by id.
func namedEntities(m *model.Model) map[string]named {
	out := map[string]named{}
	for _, x := range model.MooringIDs(m) {
		switch n := x.Item.(type) {
		case *model.Key:
			out[*x.ID] = named{"key", n.Name}
		case *model.Class:
			out[*x.ID] = named{"class", string(n.Name)}
		case *model.FailoverPeer:
			out[*x.ID] = named{"failover peer", string(n.Name)}
		}
	}
	return out
}

// holderRef is one statement naming a key, class or failover peer.
type holderRef struct {
	kind   string // the effect's Key
	name   string // the name it holds
	fold   bool   // keys compare case-folded
	region any    // the region holding it
	item   any    // the holder: zone, subclass, param or permit
}

// holders are the references of m, at any depth.
func holders(m *model.Model) []holderRef {
	var out []holderRef
	arg := func(p []model.Value) (string, bool) {
		if len(p) != 1 {
			return "", false
		}
		if t, ok := p[0].(model.Text); ok {
			return string(t), true
		}
		return strings.Trim(p[0].Canonical(), `"`), true
	}
	var walk func(v reflect.Value)
	walk = func(v reflect.Value) {
		if f := v.Elem().FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				it := f.Index(i).Elem()
				if it.Kind() != reflect.Pointer || it.IsNil() || it.Elem().Kind() != reflect.Struct {
					continue
				}
				switch n := it.Interface().(type) {
				case *model.Zone:
					for _, zi := range n.Body {
						if p, ok := zi.(*model.Param); ok && p.Name == "key" {
							if s, ok := arg(p.Args); ok {
								out = append(out, holderRef{"key", s, true, n, n})
							}
						}
					}
				case *model.Subclass:
					out = append(out, holderRef{"class", string(n.Class), false, n, n})
				case *model.Param:
					if s, ok := arg(n.Args); ok {
						switch n.Name {
						case "omapi-key":
							out = append(out, holderRef{"omapi-key", s, true, v.Interface(), n})
						case "failover peer":
							out = append(out, holderRef{"failover peer", s, false, v.Interface(), n})
						}
					}
				case *model.Permit:
					if (n.Keyword == "allow members of" || n.Keyword == "deny members of") && len(n.Args) == 1 {
						if s, ok := arg(n.Args); ok {
							out = append(out, holderRef{"permit", s, false, v.Interface(), n})
						}
					}
				}
				walk(it)
			}
		}
		if f := v.Elem().FieldByName("Elsifs"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				walk(f.Index(i))
			}
		}
		if f := v.Elem().FieldByName("Else"); f.IsValid() && f.Kind() == reflect.Pointer && !f.IsNil() {
			walk(f)
		}
	}
	if m != nil && m.Global != nil {
		walk(reflect.ValueOf(m.Global))
	}
	return out
}

// ReferenceEffects lists the references that follow a rename from base to
// head: for each key, class and failover peer in both models by id with a
// different name, one Effect per holder in head that names the new name
// (a zone's key, an omapi-key statement, a subclass's class, a pool's
// permit, a pool's or shared network's failover peer), with Old and New the
// names. Only a holder that followed the rename is one: head's holder must
// also be in base (same holder id and kind) naming the old name (keys
// compared case-folded). Holders of entities created in the draft and
// references added to an existing holder are ordinary changes, not
// reference effects. A model with no rename has none.
func ReferenceEffects(base, head *model.Model) []Effect {
	was, now := namedEntities(base), namedEntities(head)
	newToOld := map[named]string{}
	for id, n := range now {
		if o, ok := was[id]; ok && o.name != n.name {
			newToOld[named{n.kind, n.name}] = o.name
			if n.kind == "class" {
				newToOld[named{"permit", n.name}] = o.name
			}
			if n.kind == "key" {
				newToOld[named{"omapi-key", n.name}] = o.name
			}
		}
	}
	if len(newToOld) == 0 {
		return nil
	}
	pools := map[any]string{}
	for subj, t := range collect(head) {
		pools[t.ptr] = subj
	}
	type heldKey struct{ id, kind string }
	inBase := map[heldKey][]holderRef{}
	for _, b := range holders(base) {
		k := heldKey{holderID(b), b.kind}
		inBase[k] = append(inBase[k], b)
	}
	var out []Effect
	for _, h := range holders(head) {
		var old string
		var ok bool
		for k, o := range newToOld {
			if k.kind == h.kind && (k.name == h.name || h.fold && foldKey(k.name) == foldKey(h.name)) {
				old, ok = o, true
			}
		}
		if !ok {
			continue
		}
		followed := slices.ContainsFunc(inBase[heldKey{holderID(h), h.kind}], func(b holderRef) bool {
			return b.name == old || h.fold && foldKey(b.name) == foldKey(old)
		})
		if !followed {
			continue
		}
		out = append(out, Effect{ID: holderID(h), Subject: holderSubject(head, h, pools), Key: h.kind, Old: old, New: h.name, Kind: EffectReference})
	}
	return out
}

// holderID is the id of the entity holding the reference: the zone or
// subclass itself, else the region its statement is in ("" in the global
// scope or a branch).
func holderID(h holderRef) string {
	switch h.item.(type) {
	case *model.Zone, *model.Subclass:
		return model.IDOf(h.item)
	}
	return model.IDOf(h.region)
}

// holderSubject is the readable subject of a holder.
func holderSubject(m *model.Model, h holderRef, pools map[any]string) string {
	switch n := h.item.(type) {
	case *model.Zone:
		return "Zone(" + n.Name + ")"
	case *model.Subclass:
		return "Subclass(" + string(n.Class) + " " + n.Data.Canonical() + ")"
	}
	if h.kind == "omapi-key" {
		return "omapi-key in " + model.ParentLabelOf(m, h.item)
	}
	switch r := h.region.(type) {
	case *model.Pool:
		if s, ok := pools[r]; ok {
			return s
		}
	case *model.SharedNetwork:
		return "SharedNetwork(" + r.Name + ")"
	}
	return model.ParentLabel(h.region)
}

// WithReferences returns effects with refs added, minus every plain changed
// effect for a subject and key a reference effect already reports.
func WithReferences(effects, refs []Effect) []Effect {
	if len(refs) == 0 {
		return effects
	}
	type sk struct{ s, k string }
	have := map[sk]bool{}
	for _, r := range refs {
		have[sk{r.Subject, r.Key}] = true
	}
	var out []Effect
	for _, e := range effects {
		if e.Kind == EffectChanged && have[sk{e.Subject, e.Key}] {
			continue
		}
		out = append(out, e)
	}
	return append(out, refs...)
}
