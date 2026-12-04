package draft

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
)

// EffectKind says how an effective value changed for a host or pool.
type EffectKind string

// The kinds of Effect.
const (
	// EffectChanged: the key has a different value or conditionality.
	EffectChanged EffectKind = "changed"
	// EffectAdded: the key is effective only in the head.
	EffectAdded EffectKind = "added"
	// EffectRemoved: the key is effective only in the base.
	EffectRemoved EffectKind = "removed"
	// EffectMovedSubnet: the host now falls in a different subnet.
	EffectMovedSubnet EffectKind = "moved-subnet"
	// EffectMovedParent: the host is now declared in a different region
	// (a parent move, leg 7a), whether or not its values change.
	EffectMovedParent EffectKind = "moved"
)

// Effect is one change of the effective configuration of a host or pool.
// Subject is "host NAME" or "pool NETWORK/PREFIX LOW-HIGH"; Key is the
// semantic.Effective key ("subnet" for a move); Old and New are the
// effective values, secret-masked, and empty on the missing side.
// Conditional is true when either side's value is conditional.
//
// ID is the id of the entity the effect is about (the host, pool, holder,
// key or subnet), "" when no entity holds it (a reference in the global
// scope).
type Effect struct {
	ID          string
	Subject     string
	Key         string
	Old, New    string
	Conditional bool
	Kind        EffectKind
}

// target is a host or pool of one model, with its subject and subnet.
type target struct {
	ptr    any
	subnet string // "network/prefix", empty when none
	parent string // the enclosing region, as model.ParentLabel names it
}

// collect returns the hosts and pools of m keyed by subject. A repeated
// subject gets a "#n" suffix, n counting from 2.
func collect(m *model.Model) map[string]target {
	out := map[string]target{}
	add := func(subj string, t target) {
		key := subj
		for n := 2; ; n++ {
			if _, dup := out[key]; !dup {
				break
			}
			key = fmt.Sprintf("%s#%d", subj, n)
		}
		out[key] = t
	}
	var walk func(items []model.Item, parent string)
	walk = func(items []model.Item, parent string) {
		for _, it := range items {
			switch v := it.(type) {
			case *model.Host:
				t := target{ptr: v, parent: parent}
				if s, ok := semantic.HostSubnet(m, v); ok {
					t.subnet = subnetText(s)
				}
				add("host "+v.Name, t)
			case *model.Pool:
				t := target{ptr: v}
				subj := "pool"
				if s, ok := semantic.PoolSubnet(m, v); ok {
					t.subnet = subnetText(s)
					subj += " " + t.subnet
				}
				for _, pi := range v.Body {
					if r, ok := pi.(*model.Range); ok {
						subj += " " + r.Low.String()
						if r.High.IsValid() {
							subj += "-" + r.High.String()
						}
						break
					}
				}
				add(subj, t)
				walk(items2(v.Body), parent)
			case *model.Subnet:
				walk(items2(v.Body), model.ParentLabel(v))
			case *model.SharedNetwork:
				walk(items2(v.Body), model.ParentLabel(v))
			case *model.Group:
				walk(items2(v.Body), model.ParentLabel(v))
			}
		}
	}
	if m != nil && m.Global != nil {
		walk(items2(m.Global.Body), model.ParentLabel(m.Global))
	}
	return out
}

// items2 widens a body to []model.Item.
func items2[T model.Item](body []T) []model.Item {
	out := make([]model.Item, len(body))
	for i, b := range body {
		out[i] = b
	}
	return out
}

func subnetText(s *model.Subnet) string {
	ones := 0
	for _, b := range s.Netmask.AsSlice() {
		for ; b != 0; b <<= 1 {
			ones++
		}
	}
	return fmt.Sprintf("%s/%d", s.Network, ones)
}

// Effects lists the changes of effective configuration from base to head.
// A host (by name) or pool (by subnet and range) in both models gets one
// Effect per semantic.Effective key whose value or conditionality differs,
// and a moved-subnet Effect when its subnet differs (an empty subnet means
// placed nowhere; then only the move is reported, as nothing else compares).
// A host pair also gets identity Effects (R14): Key "fixed-address" (the
// address list), "hardware" (the MAC) and "client-id" (the client
// identifier, instead of its option key). A subject in one model only is
// one added or removed Effect with an empty Key. renames maps old host names to new ones: such a pair is compared
// under the new name, instead of being a removal and an addition. Values
// are the masked canonical texts; a secret is never in an Effect. The
// result is ordered by subject, then key. Effects works on masked copies
// of base and head, so no value it reads can hold a secret, whatever
// semantic.Effective does.
func Effects(base, head *model.Model, renames map[string]string) ([]Effect, error) {
	base, err := base.Masked()
	if err != nil {
		return nil, err
	}
	head, err = head.Masked()
	if err != nil {
		return nil, err
	}
	bt, ht := collect(base), collect(head)
	type pair struct {
		subj       string
		b, h       target
		hasB, hasH bool
	}
	var pairs []pair
	// A renamed host pairs with its new name only: a rename source is never
	// paired by name in base, nor a rename target by name in head.
	targets := map[string]bool{}
	for _, n := range renames {
		targets["host "+n] = true
	}
	paired := map[string]bool{} // head subjects already matched
	for subj, b := range bt {
		ns := subj
		if n, ok := renames[strings.TrimPrefix(subj, "host ")]; ok && strings.HasPrefix(subj, "host ") {
			ns = "host " + n
		} else if targets[subj] {
			ns = ""
		}
		if h, ok := ht[ns]; ok && ns != "" && !paired[ns] {
			pairs = append(pairs, pair{ns, b, h, true, true})
			paired[ns] = true
			continue
		}
		pairs = append(pairs, pair{subj: subj, b: b, hasB: true})
	}
	for subj, h := range ht {
		if !paired[subj] {
			pairs = append(pairs, pair{subj: subj, h: h, hasH: true})
		}
	}
	slices.SortFunc(pairs, func(x, y pair) int { return strings.Compare(x.subj, y.subj) })
	var out []Effect
	ids := map[string]string{} // the entity id of each subject, the head's else the base's
	for _, p := range pairs {
		if p.hasB {
			ids[p.subj] = model.IDOf(p.b.ptr)
		}
		if p.hasH {
			ids[p.subj] = model.IDOf(p.h.ptr)
		}
		switch {
		case !p.hasH:
			out = append(out, Effect{Subject: p.subj, Kind: EffectRemoved})
			continue
		case !p.hasB:
			out = append(out, Effect{Subject: p.subj, Kind: EffectAdded})
			continue
		}
		if p.b.subnet != p.h.subnet && strings.HasPrefix(p.subj, "host ") {
			out = append(out, Effect{Subject: p.subj, Key: "subnet", Old: p.b.subnet, New: p.h.subnet, Kind: EffectMovedSubnet})
		}
		if p.b.parent != p.h.parent && strings.HasPrefix(p.subj, "host ") {
			out = append(out, Effect{Subject: p.subj, Key: "parent", Old: p.b.parent, New: p.h.parent, Kind: EffectMovedParent})
		}
		if hb, ok := p.b.ptr.(*model.Host); ok {
			out = append(out, diffValues(p.subj, hostIdentity(hb), hostIdentity(p.h.ptr.(*model.Host)))...)
		}
		ob, ok1, err := effective(base, p.b.ptr)
		if err != nil {
			return nil, fmt.Errorf("draft: effects of %s in base: %w", p.subj, err)
		}
		nb, ok2, err := effective(head, p.h.ptr)
		if err != nil {
			return nil, fmt.Errorf("draft: effects of %s in head: %w", p.subj, err)
		}
		if !ok1 || !ok2 {
			continue // placed nowhere on a side: nothing to compare
		}
		if strings.HasPrefix(p.subj, "host ") {
			// The client ID is reported as identity, under its own key.
			moveKey(ob, clientIDKey, keyClientID)
			moveKey(nb, clientIDKey, keyClientID)
		}
		out = append(out, diffValues(p.subj, ob, nb)...)
	}
	for i := range out {
		out[i].ID = ids[out[i].Subject]
	}
	slices.SortStableFunc(out, func(x, y Effect) int {
		if c := strings.Compare(x.Subject, y.Subject); c != 0 {
			return c
		}
		return strings.Compare(x.Key, y.Key)
	})
	return out, nil
}

// Keys of the host identity Effects (R14, dhcpres EFFECTS): a host's
// addresses, MAC and client ID changing is a change of what it is.
const (
	keyFixedAddress = "fixed-address"
	keyHardware     = "hardware"
	keyClientID     = "client-id"
	// clientIDKey is the semantic.Effective key of the client identifier.
	clientIDKey = "dhcp.dhcp-client-identifier"
)

// hostIdentity is the fixed-address list and hardware of h as canonical
// texts, keyed like Effects; absent ones are left out. Neither ever holds
// a secret.
func hostIdentity(h *model.Host) map[string]semantic.Value {
	out := map[string]semantic.Value{}
	for _, it := range h.Body {
		switch v := it.(type) {
		case *model.FixedAddress:
			var as []string
			for _, a := range v.Addrs {
				as = append(as, a.Canonical())
			}
			out[keyFixedAddress] = semantic.Value{Value: strings.Join(as, ", ")}
		case *model.Hardware:
			out[keyHardware] = semantic.Value{Value: v.MAC.Canonical()}
		}
	}
	return out
}

// moveKey renames key from to to in m, when present.
func moveKey(m map[string]semantic.Value, from, to string) {
	if v, ok := m[from]; ok {
		delete(m, from)
		m[to] = v
	}
}

// effective is semantic.Effective, with ok false (and no error) for a
// target placed in no declared subnet.
func effective(m *model.Model, t any) (map[string]semantic.Value, bool, error) {
	v, err := semantic.Effective(m, t)
	if errors.Is(err, semantic.ErrNotPlaced) {
		return nil, false, nil
	}
	return v, err == nil, err
}

// diffValues is the per-key Effects of one subject.
func diffValues(subj string, ob, nb map[string]semantic.Value) []Effect {
	keys := make([]string, 0, len(ob)+len(nb))
	for k := range ob {
		keys = append(keys, k)
	}
	for k := range nb {
		if _, ok := ob[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var out []Effect
	for _, k := range keys {
		o, oko := ob[k]
		n, okn := nb[k]
		e := Effect{Subject: subj, Key: k, Old: o.Value, New: n.Value, Conditional: o.Conditional || n.Conditional}
		switch {
		case oko && !okn:
			e.Kind = EffectRemoved
		case !oko && okn:
			e.Kind = EffectAdded
		case o.Value != n.Value || o.Conditional != n.Conditional:
			e.Kind = EffectChanged
		default:
			continue
		}
		out = append(out, e)
	}
	return out
}
