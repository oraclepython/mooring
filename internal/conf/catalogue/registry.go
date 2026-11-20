package catalogue

import (
	"errors"
	"strings"
)

// Fixed errors from Registry.
var (
	errRegSpace      = errors.New("option space is not defined or is not supported")
	errRegBuiltin    = errors.New("a built-in option may not be redefined differently")
	errRegRedefined  = errors.New("option is already defined differently")
	errRegCodeClash  = errors.New("option code is already used by another option in the space")
	errRegFormat     = errors.New("option format is not valid")
	errRegName       = errors.New("option name is empty")
	errRegSpaceDup   = errors.New("option space is already defined")
	errRegSpaceWidth = errors.New("option space widths are not valid")
)

// Registry is the per-file view of option spaces and options: the built-ins
// plus whatever the file has defined so far. Registries do not share state.
type Registry struct {
	spaces map[string]*OptionSpace
	opts   map[string]*Option   // "space\x00name", user definitions only
	codes  map[spaceCode]string // user definitions: space and code to name
}

// NewRegistry returns a registry holding only the built-in spaces and options.
func NewRegistry() *Registry {
	return &Registry{
		spaces: map[string]*OptionSpace{},
		opts:   map[string]*Option{},
		codes:  map[spaceCode]string{},
	}
}

// Space returns the option space called name, built-in or defined here.
// Space names match case-insensitively, as dhcpd's universe hash does
// (do_case_hash, common/tables.c:35-36; parse.c:1717 looks up encapsulate).
func (r *Registry) Space(name string) (*OptionSpace, bool) {
	name = strings.ToLower(name)
	if s, ok := r.spaces[name]; ok {
		return s, true
	}
	for _, s := range builtinSpaces {
		if s.Name == name {
			return s, true
		}
	}
	return nil, false
}

// Option returns the option called name in space: a definition made in this
// registry, else the built-in. Space and option names match
// case-insensitively (do_case_hash, common/tables.c:35-38).
func (r *Registry) Option(space, name string) (*Option, bool) {
	space, name = strings.ToLower(space), strings.ToLower(name)
	if o, ok := r.opts[space+"\x00"+name]; ok {
		return o, true
	}
	return BuiltinOption(space, name)
}

// DefineSpace adds a user-defined option space. A name already in use, built-in
// or not, is refused (dhcpd would add a second universe under the same name,
// common/parse.c:1503-1504); widths must be valid.
func (r *Registry) DefineSpace(s *OptionSpace) error {
	if s == nil || s.Name == "" {
		return errRegSpaceWidth
	}
	if _, ok := r.Space(s.Name); ok {
		return errRegSpaceDup
	}
	if (s.CodeWidth != 1 && s.CodeWidth != 2 && s.CodeWidth != 4) ||
		(s.LengthWidth != 1 && s.LengthWidth != 2) {
		return errRegSpaceWidth
	}
	c := *s
	r.spaces[strings.ToLower(s.Name)] = &c
	return nil
}

// Define adds an option definition. The space must exist and be supported, the
// code must fit the space's code width and the format must compile
// (FormatGrammar, with the spaces known to this registry for 'E').
//
// A built-in option may be defined again only identically (same space, name,
// code and format); dhcpd instead drops the built-in and takes the new
// definition (server/confpars.c:745-756), which Mooring refuses (leg 3 notes
// §3). A user definition likewise only repeats identically. A code already used
// by another option in the space is refused: dhcpd silently replaces the
// code-to-name mapping and keeps both names (common/parse.c:1741-1763), leaving
// the old option undecodable by code.
func (r *Registry) Define(o *Option) error {
	if o == nil || o.Name == "" {
		return errRegName
	}
	lo := *o // names are stored lower-cased, as Option looks them up
	lo.Space, lo.Name = strings.ToLower(o.Space), strings.ToLower(o.Name)
	o = &lo
	s, ok := r.Space(o.Space)
	if !ok || s.Unsupported != "" {
		return errRegSpace
	}
	if o.Code < 0 || o.Code > codeMax(s.CodeWidth) {
		return errDefCodeRange
	}
	known := func(n string) bool { _, ok := r.Space(n); return ok }
	if _, err := FormatGrammar(o.Format, known); err != nil {
		return errRegFormat
	}
	if b, ok := BuiltinOption(o.Space, o.Name); ok {
		if b.Code == o.Code && sameFormat(b.Format, o.Format) {
			return nil
		}
		return errRegBuiltin
	}
	if u, ok := r.opts[o.Space+"\x00"+o.Name]; ok {
		if u.Code == o.Code && sameFormat(u.Format, o.Format) {
			return nil
		}
		return errRegRedefined
	}
	if _, ok := BuiltinOptionByCode(o.Space, o.Code); ok {
		return errRegCodeClash
	}
	if _, ok := r.codes[spaceCode{o.Space, o.Code}]; ok {
		return errRegCodeClash
	}
	c := *o
	r.opts[o.Space+"\x00"+o.Name] = &c
	r.codes[spaceCode{o.Space, o.Code}] = o.Name
	return nil
}

// canonFormat rewrites a trailing 'A' over a single element to 'a' on that
// element ("IA" becomes "Ia"): both mean a list of one kind of value. A
// multi-element format keeps its 'A' (an array of records differs from a record
// ending in an array, "IBA" versus "IBa"). Encapsulation and enumeration
// elements ('E<space>.', 'N<enum>.') and "Dc" count as one element.
func canonFormat(f string) string {
	body, ok := strings.CutSuffix(f, "A")
	if !ok || body == "" {
		return f
	}
	n := 1
	switch body[0] {
	case 'E', 'N':
		n = strings.IndexByte(body, '.') + 1
	case 'D':
		if len(body) > 1 && body[1] == 'c' {
			n = 2
		}
	}
	if n == len(body) {
		return body + "a"
	}
	return f
}

// sameFormat reports whether two format strings mean the same thing.
func sameFormat(a, b string) bool { return canonFormat(a) == canonFormat(b) }
