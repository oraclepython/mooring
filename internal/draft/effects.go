package draft

import (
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
)

// Effect is one change of the effective configuration of a host or pool.
// Subject is "host NAME" or "pool NETWORK/PREFIX LOW-HIGH"; Key is the
// semantic.Effective key ("subnet" for a move); Old and New are the
// effective values, secret-masked, and empty on the missing side.
// Conditional is true when either side's value is conditional.
type Effect struct {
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
	var walk func(items []model.Item)
	walk = func(items []model.Item) {
		for _, it := range items {
			switch v := it.(type) {
			case *model.Host:
				t := target{ptr: v}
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
				walk(items2(v.Body))
			case *model.Subnet:
				walk(items2(v.Body))
			case *model.SharedNetwork:
				walk(items2(v.Body))
			case *model.Group:
				walk(items2(v.Body))
			}
		}
	}
	if m != nil && m.Global != nil {
		walk(items2(m.Global.Body))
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

// Effects lists, for every host (by name) and pool (by subnet and range)
// present in both models, the keys whose semantic.Effective value differs
// between base and head, and a host that moved to another subnet. Values
// are the masked canonical texts; a secret is never in an Effect. The
// result is ordered by subject, then key.
func Effects(base, head *model.Model) ([]Effect, error) {
	bt, ht := collect(base), collect(head)
	subjects := make([]string, 0, len(bt))
	for s := range bt {
		if _, ok := ht[s]; ok {
			subjects = append(subjects, s)
		}
	}
	slices.Sort(subjects)
	var out []Effect
	for _, subj := range subjects {
		b, h := bt[subj], ht[subj]
		if b.subnet != h.subnet && strings.HasPrefix(subj, "host ") {
			out = append(out, Effect{Subject: subj, Key: "subnet", Old: b.subnet, New: h.subnet, Kind: EffectMovedSubnet})
		}
		ob, err := semantic.Effective(base, b.ptr)
		if err != nil {
			return nil, fmt.Errorf("draft: effects of %s in base: %w", subj, err)
		}
		nb, err := semantic.Effective(head, h.ptr)
		if err != nil {
			return nil, fmt.Errorf("draft: effects of %s in head: %w", subj, err)
		}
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
	}
	return out, nil
}
