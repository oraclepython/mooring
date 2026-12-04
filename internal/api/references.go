package api

import (
	"reflect"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// A rename of a key, class or failover peer rewrites every structural
// reference to the old name in the same edit (leg 13b, design 5.5). Names
// inside expressions are data and are never touched.

// renameKeyRefs points every zone's key and every omapi-key statement, at
// any depth, that names the key with the folded name oldID at newName.
func renameKeyRefs(m *model.Model, oldID, newName string) {
	for _, d := range findDecls(m, false, "") {
		z := d.it.(*model.Zone)
		if _, p := param(z.Body, "key"); namesKey(p, oldID) {
			p.Args = keyArgs(newName)
		}
	}
	walkRegions(m, func(it any, _ string, _ reflect.Value, _ int) bool {
		if p, ok := it.(*model.Param); ok && p.Name == "omapi-key" && namesKey(p, oldID) {
			p.Args = keyArgs(newName)
		}
		return true
	})
}

// keyArgs are the argument of a statement naming the key newName.
func keyArgs(name string) []model.Value {
	p, err := zoneKeyParam(name)
	if err != nil {
		return []model.Value{model.Text(name)}
	}
	return p.Args
}

// renameClassRefs points every subclass of the class old and every permit
// "allow members of" and "deny members of" naming it at the class new.
func renameClassRefs(m *model.Model, old, new string) {
	walkRegions(m, func(it any, _ string, _ reflect.Value, _ int) bool {
		switch n := it.(type) {
		case *model.Subclass:
			if string(n.Class) == old {
				n.Class = model.Text(new)
			}
		case *model.Permit:
			if (n.Keyword == "allow members of" || n.Keyword == "deny members of") && len(n.Args) == 1 && valueText(n.Args[0]) == old {
				n.Args = []model.Value{model.Text(new)}
			}
		}
		return true
	})
}

// renamePeerRefs points every "failover peer" statement, at any depth, that
// names the peer old at the peer new.
func renamePeerRefs(m *model.Model, old, new string) {
	walkRegions(m, func(it any, _ string, _ reflect.Value, _ int) bool {
		if p, ok := it.(*model.Param); ok && p.Name == failoverName && len(p.Args) == 1 && valueText(p.Args[0]) == old {
			p.Args = []model.Value{model.Text(new)}
		}
		return true
	})
}
