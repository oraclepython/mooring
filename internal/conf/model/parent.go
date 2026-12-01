package model

import (
	"math/bits"
	"reflect"
	"strconv"
)

// SubnetKey is a subnet's natural key: "<network>_<prefix>", or
// "<network>_<netmask>" for a netmask CIDR cannot express. The API's
// /v1/subnets/{net} key and the subnet parent label use it.
func SubnetKey(s *Subnet) string {
	if s.Netmask.Is4() {
		b := s.Netmask.As4()
		m := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
		if n := bits.LeadingZeros32(^m); m<<n == 0 {
			return s.Network.String() + "_" + strconv.Itoa(n)
		}
	}
	return s.Network.String() + "_" + s.Netmask.String()
}

// ParentLabel names region r, as a declaration's parent, by natural key in
// the API's request form: "global", "shared-network:NAME",
// "subnet:NETWORK_PREFIX" (SubnetKey), "group:ID" (the stable ID, so a
// reorder is not a move) or, for an if, switch, on or define, "block:ID".
// Any other region is named by its type ("Class", "Elsif", "Else", ...):
// ParentLabelOf names an elsif or else branch, or a switch case, by its
// block.
func ParentLabel(r any) string {
	if id := BlockID(r); id != "" {
		return "block:" + id
	}
	switch v := r.(type) {
	case *SharedNetwork:
		return "shared-network:" + v.Name
	case *Subnet:
		return "subnet:" + SubnetKey(v)
	case *Group:
		return "group:" + v.ID
	case *Global, nil:
		return "global"
	}
	return reflect.TypeOf(r).Elem().Name()
}

// ParentOf returns the region of m whose Body holds it (compared by
// pointer), or nil when none does. A conditional's branches are regions
// of their own (*Elsif, *Else).
func ParentOf(m *Model, it any) any {
	var find func(v reflect.Value) any
	find = func(v reflect.Value) any {
		if f := v.Elem().FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				x := f.Index(i).Elem()
				if x.Kind() != reflect.Pointer || x.IsNil() || x.Elem().Kind() != reflect.Struct {
					continue
				}
				if x.Interface() == it {
					return v.Interface()
				}
				if r := find(x); r != nil {
					return r
				}
			}
		}
		if f := v.Elem().FieldByName("Elsifs"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				if r := find(f.Index(i)); r != nil {
					return r
				}
			}
		}
		if f := v.Elem().FieldByName("Else"); f.IsValid() && f.Kind() == reflect.Pointer && !f.IsNil() {
			return find(f)
		}
		return nil
	}
	if m == nil || m.Global == nil {
		return nil
	}
	return find(reflect.ValueOf(m.Global))
}

// ParentLabelOf names the region of m holding item it as ParentLabel does,
// and an item inside a branch by its block and branch (0-based, among the
// block's own branches): "block:ID/elsif/N", "block:ID/else", and inside a
// switch "block:ID/cases/N" or "block:ID/default" after the N-th case label
// or the default label. A switch's labels, and statements before its first
// label, are labelled "block:ID".
func ParentLabelOf(m *Model, it any) string {
	r := ParentOf(m, it)
	switch v := r.(type) {
	case *Elsif, *Else:
		for _, b := range Blocks(m) {
			iff, ok := b.Block.(*If)
			if !ok {
				continue
			}
			if e, ok := v.(*Else); ok && iff.Else == e {
				return "block:" + iff.ID + "/else"
			}
			for n, e := range iff.Elsifs {
				if e == v {
					return "block:" + iff.ID + "/elsif/" + strconv.Itoa(n)
				}
			}
		}
	case *Switch:
		label, cases := "", 0
		for _, x := range v.Body {
			switch x.(type) {
			case *Case:
				label = "/cases/" + strconv.Itoa(cases)
				cases++
				continue
			case *SwitchDefault:
				label = "/default"
				continue
			}
			if x == it {
				return "block:" + v.ID + label
			}
		}
	}
	return ParentLabel(r)
}
