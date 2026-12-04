package ns10

import (
	"cmp"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/profile"
)

type nsProfile struct{}

func init() { profile.Register(nsProfile{}) }

func (nsProfile) Name() string { return Name }

func (nsProfile) Check(m *model.Model) ([]model.SemanticFinding, error) { return Check(m) }

func rangeText(r *Range) string {
	if r == nil {
		return ""
	}
	return r.String()
}

// Effects lists the range changes from base to head, sorted by subject, key.
func (nsProfile) Effects(base, head *model.Model) []profile.Effect {
	b, err1 := Decode(base)
	h, err2 := Decode(head)
	if err1 != nil || err2 != nil {
		return nil
	}
	keys := map[string]bool{}
	for k := range b.Subnets {
		keys[k] = true
	}
	for k := range h.Subnets {
		keys[k] = true
	}
	var out []profile.Effect
	for key := range keys {
		bo, ho := b.Subnets[key], h.Subnets[key]
		for _, p := range []struct {
			key      string
			old, new *Range
		}{{"static_range", bo.Static, ho.Static}, {"reservation_range", bo.Reservation, ho.Reservation}} {
			o, n := rangeText(p.old), rangeText(p.new)
			if o == n {
				continue
			}
			kind := "changed"
			switch {
			case o == "":
				kind = "added"
			case n == "":
				kind = "removed"
			}
			id := ""
			for _, m := range []*model.Model{head, base} {
				if _, ok := model.NameByID(m, key); ok && id == "" {
					id = key
				}
			}
			out = append(out, profile.Effect{Subject: "subnet " + strings.Replace(label(key, head, base), "_", "/", 1), Key: p.key, Old: o, New: n, Kind: kind, ID: id})
		}
	}
	slices.SortFunc(out, func(a, b profile.Effect) int {
		return cmp.Or(cmp.Compare(a.Subject, b.Subject), cmp.Compare(a.Key, b.Key))
	})
	return out
}

// label is the readable name of the subnet keyed by key: its SubnetKey in
// the first of ms that has it, else key itself (an orphan entry).
func label(key string, ms ...*model.Model) string {
	for _, m := range ms {
		if n, ok := model.NameByID(m, key); ok {
			return n
		}
	}
	return key
}
