// Package history builds change-history entries (leg 15c, design §7): when
// a revision becomes applied, the previously applied model and the new one
// are compared per Mooring id, and each entity created, deleted or changed
// gets one store.HistoryEntry. Field changes are the words of the semantic
// diff (equiv.Diff); changes outside any entity go to one "global" entry.
// Secrets are masked in every text and snapshot.
package history

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/store"
)

// Snapshot returns the stored snapshot of the entity with id in m (hosts only; see Compute).
type Snapshot func(m *model.Model, id string) (json.RawMessage, error)

// Input is the two applied models and how to snapshot and mask.
type Input struct {
	Before, After *model.Model
	Snapshot      Snapshot // nil: hosts get the JSON of the model item too
	Secrets       []string // literal secret values to mask (caller passes live.KeySecrets values of both models)
}

const global = "global"

// Compute returns one entry per entity created, deleted or changed from
// Before to After. ID, Time, DeploymentID, RevisionID, Cause, By, Actor, Via
// and Reason are left empty for the caller.
func Compute(in Input) ([]store.HistoryEntry, error) {
	changes, err := equiv.Diff(in.Before, in.After)
	if err != nil {
		return nil, fmt.Errorf("history: diff: %w", err)
	}
	before, after := model.MooringIDs(in.Before), model.MooringIDs(in.After)
	bByID, aByID := index(before), index(after)

	attributed := map[string][]store.HistoryChange{}
	var globals []store.HistoryChange
	for _, c := range changes {
		anchors := after
		if c.Kind == equiv.Removed {
			anchors = before
		}
		hc := store.HistoryChange{Path: c.Path, Kind: c.Kind.String(),
			Before: deploy.Mask(c.Old, in.Secrets), After: deploy.Mask(c.New, in.Secrets)}
		if id, ok := owner(anchors, c.Path); ok {
			attributed[id] = append(attributed[id], hc)
		} else {
			globals = append(globals, hc)
		}
	}

	var out []store.HistoryEntry
	for _, x := range after {
		id := *x.ID
		if _, was := bByID[id]; !was {
			e, err := entry(in, "created", x, nil, in.After)
			if err != nil {
				return nil, err
			}
			e.Changes = attributed[id]
			out = append(out, e)
		} else if cs := attributed[id]; len(cs) > 0 {
			e, err := entry(in, "changed", x, bByID[id], in.After)
			if err != nil {
				return nil, err
			}
			e.Changes, err = withFields(in, id, cs, bByID[id], &x)
			if err != nil {
				return nil, err
			}
			out = append(out, e)
		}
	}
	for _, x := range before {
		id := *x.ID
		if _, is := aByID[id]; is {
			continue
		}
		e, err := entry(in, "deleted", x, &x, in.Before)
		if err != nil {
			return nil, err
		}
		e.Changes = attributed[id]
		out = append(out, e)
	}
	if len(globals) > 0 {
		out = append(out, store.HistoryEntry{Entity: global, Kind: global, Action: "changed",
			IPs: []string{}, Changes: globals})
	}
	return out, nil
}

func index(xs []model.IDAt) map[string]*model.IDAt {
	m := make(map[string]*model.IDAt, len(xs))
	for i := range xs {
		m[*xs[i].ID] = &xs[i]
	}
	return m
}

// owner returns the id of the longest anchor that is path or a prefix of it.
func owner(anchors []model.IDAt, path string) (string, bool) {
	best, id := -1, ""
	for _, a := range anchors {
		if (path == a.Path || strings.HasPrefix(path, a.Path+"/")) && len(a.Path) > best {
			best, id = len(a.Path), *a.ID
		}
	}
	return id, best >= 0
}

// entry builds the entry for x (the item the name, IPs and MAC come from).
// Before and After snapshots: created has none before, deleted none after.
func entry(in Input, action string, x model.IDAt, prev *model.IDAt, _ *model.Model) (store.HistoryEntry, error) {
	kind, _ := model.KindOf(x.Item)
	e := store.HistoryEntry{Entity: *x.ID, Kind: string(kind), Action: action, IPs: []string{}}
	e.Name, e.IPs, e.MAC = describe(x.Item)
	id := *x.ID
	var err error
	if action != "created" {
		if e.Before, err = snapshot(in, in.Before, kind, id, prev.Item); err != nil {
			return e, err
		}
	}
	if action != "deleted" {
		if e.After, err = snapshot(in, in.After, kind, id, x.Item); err != nil {
			return e, err
		}
	}
	return e, nil
}

func snapshot(in Input, m *model.Model, kind model.Kind, id string, item any) (json.RawMessage, error) {
	var raw json.RawMessage
	var err error
	if kind == "host" && in.Snapshot != nil {
		if raw, err = in.Snapshot(m, id); err != nil {
			return nil, fmt.Errorf("history: snapshot %s: %w", id, err)
		}
	} else if raw, err = model.MarshalItemMasked(item); err != nil {
		return nil, fmt.Errorf("history: snapshot %s: %w", id, err)
	}
	return json.RawMessage(maskJSON(string(raw), in.Secrets)), nil
}

// maskJSON replaces every literal secret in a JSON text. deploy.Mask is for
// config text: its keyword pattern would break the JSON around a masked key.
func maskJSON(s string, secrets []string) string {
	vs := slices.Clone(secrets)
	slices.SortFunc(vs, func(a, b string) int {
		if c := len(b) - len(a); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	for _, v := range vs {
		if v == "" {
			continue
		}
		q, _ := json.Marshal(v)
		s = strings.ReplaceAll(s, string(q[1:len(q)-1]), "[REDACTED]")
	}
	return s
}

// describe returns the name, fixed addresses and ethernet MAC of an entity.
func describe(it any) (name string, ips []string, mac string) {
	ips = []string{}
	switch v := it.(type) {
	case *model.Host:
		for _, b := range v.Body {
			switch n := b.(type) {
			case *model.Hardware:
				if strings.EqualFold(n.MAC.Type, "ethernet") {
					mac = n.MAC.Addr.Canonical()
				}
			case *model.FixedAddress:
				for _, a := range n.Addrs {
					ips = append(ips, a.Canonical())
				}
			}
		}
		name = v.Name
	case *model.Subnet:
		name = model.SubnetKey(v)
	case *model.SharedNetwork:
		name = v.Name
	case *model.Group:
		name = v.Name
	case *model.Class:
		name = string(v.Name)
	case *model.Key:
		name = v.Name
	case *model.Zone:
		name = v.Name
	case *model.FailoverPeer:
		name = string(v.Name)
	case *model.Define:
		name = v.Name
	case *model.OptionSpace:
		name = v.Name
	case *model.OptionDefinition:
		space := v.Space
		if space == "" {
			space = "dhcp"
		}
		name = space + "." + v.Name
	}
	return name, ips, mac
}

// withFields adds, for a host whose anchor path changed (a rename or a move
// between parents), the host's field changes, since equiv reports such a
// host only as removed and added, or not at all inside a new group. The two models are the host alone, the
// after copy under the before name, so Diff sees the same item.
func withFields(in Input, id string, cs []store.HistoryChange, was, now *model.IDAt) ([]store.HistoryChange, error) {
	bh, ok1 := was.Item.(*model.Host)
	ah, ok2 := now.Item.(*model.Host)
	if !ok1 || !ok2 {
		return cs, nil
	}
	if was.Path == now.Path {
		return cs, nil
	}
	b, err := single(in.Before, bh, bh.Name)
	if err != nil {
		return nil, fmt.Errorf("history: diff %s: %w", id, err)
	}
	a, err := single(in.Before, ah, bh.Name)
	if err != nil {
		return nil, fmt.Errorf("history: diff %s: %w", id, err)
	}
	fields, err := equiv.Diff(b, a)
	if err != nil {
		return nil, fmt.Errorf("history: diff %s: %w", id, err)
	}
	prefix := "Global/Host(" + bh.Name + ")#0"
	for _, c := range fields {
		if c.Path != prefix && !strings.HasPrefix(c.Path, prefix+"/") {
			continue
		}
		cs = append(cs, store.HistoryChange{Path: now.Path + strings.TrimPrefix(c.Path, prefix),
			Kind: c.Kind.String(), Before: deploy.Mask(c.Old, in.Secrets), After: deploy.Mask(c.New, in.Secrets)})
	}
	return cs, nil
}

// single returns a model holding only a deep copy of host h under name.
func single(base *model.Model, h *model.Host, name string) (*model.Model, error) {
	raw, err := model.MarshalItem(h)
	if err != nil {
		return nil, err
	}
	var c *model.Host
	if err := model.UnmarshalItem(raw, &c); err != nil {
		return nil, err
	}
	c.Name = name
	return &model.Model{Version: base.Version, Global: &model.Global{Body: []model.GlobalItem{c}}}, nil
}
