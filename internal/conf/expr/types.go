package expr

import (
	"strings"

	"github.com/oraclepython/mooring/internal/conf/pos"
)

// OptionInfo is what the checker needs to know about an option: the type
// of its format (Data, or Numeric for integer formats).
type OptionInfo struct {
	Type Type
}

// OptionResolver answers whether option space.name exists; space is empty
// for the default (dhcp) space. The option catalogue implements it, so expr
// does not depend on the catalogue.
type OptionResolver interface {
	Option(space, name string) (OptionInfo, bool)
}

// ProblemKind classifies a Problem.
type ProblemKind uint8

// The problem kinds.
const (
	// TypeMismatch: the expression or an argument has the wrong type.
	TypeMismatch ProblemKind = iota + 1
	// NoMeaning: the function yields no value in this context.
	NoMeaning
	// UnknownFunction: a call of a name that is neither a dhcpd function
	// nor a function declared with `define`.
	UnknownFunction
	// UnknownOption: the option space or name does not exist.
	UnknownOption
	// Unsupported: Mooring refuses the function (see Func.Unsupported).
	Unsupported
	// ArityMismatch: a call of a built-in function has the wrong number
	// of arguments.
	ArityMismatch
	// UserArity: a call of a function declared with `define` has the wrong
	// number of arguments. dhcpd accepts it but the call logs "too many" or
	// "too few arguments" and yields no value (common/tree.c:590-606).
	UserArity
)

// String returns the kind's name.
func (k ProblemKind) String() string {
	switch k {
	case TypeMismatch:
		return "type-mismatch"
	case NoMeaning:
		return "no-meaning"
	case UnknownFunction:
		return "unknown-function"
	case UnknownOption:
		return "unknown-option"
	case Unsupported:
		return "unsupported"
	case ArityMismatch:
		return "arity-mismatch"
	case UserArity:
		return "user-arity"
	}
	return "invalid"
}

// Problem is one finding of Check. It carries a position and a kind only,
// never source text.
type Problem struct {
	Pos  pos.Pos
	Kind ProblemKind
}

// Check verifies n where a value of type want is required (Any accepts
// every type, DataOrNumeric data or numeric), in context ctx. reg resolves
// option names; nil skips option checks. funcs maps each function declared
// with `define`, by lower-case name, to its number of parameters; calls match
// it case-insensitively as dhcpd's strcasecmp binding lookup does (T:3762). Problems come in tree order.
func Check(n Node, want Type, ctx Context, reg OptionResolver, funcs map[string]int) []Problem {
	c := &checker{ctx: ctx, reg: reg, funcs: funcs}
	c.node(n, want)
	return c.out
}

type checker struct {
	ctx   Context
	reg   OptionResolver
	funcs map[string]int
	out   []Problem
}

func (c *checker) add(p pos.Pos, k ProblemKind) {
	c.out = append(c.out, Problem{Pos: p, Kind: k})
}

// fits reports whether a value of type got may stand where want is
// required. Any on either side fits: dhcpd checks those at run time.
func fits(got, want Type) bool {
	switch {
	case got == Any || want == Any:
		return true
	case want == DataOrNumeric:
		return got == Data || got == Numeric
	}
	return got == want
}

func (c *checker) node(n Node, want Type) {
	if p, ok := n.(*Paren); ok {
		c.node(p.X, want)
		return
	}
	if !fits(n.Type(), want) {
		c.add(n.Pos(), TypeMismatch)
	}
	switch n := n.(type) {
	case *OptionRef:
		if f, _ := Lookup("option"); c.ctx&f.NeedsContext == 0 {
			c.add(n.P, NoMeaning)
		}
		c.option(n)
	case *Not:
		c.node(n.X, Boolean)
	case *Binary:
		c.binary(n)
	case *Call:
		c.call(n)
	}
}

// binary checks the operands against the operator's entry and, as dhcpd's
// parser does (P:4663-4733), that two known operand types agree.
func (c *checker) binary(n *Binary) {
	f, ok := Lookup(n.Op)
	if !ok || len(f.Args) != 2 {
		c.add(n.P, UnknownFunction)
		return
	}
	c.node(n.L, f.Args[0])
	c.node(n.R, f.Args[1])
	lt, rt := n.L.Type(), n.R.Type()
	if lt != Any && rt != Any && lt != rt && fits(lt, f.Args[0]) && fits(rt, f.Args[1]) {
		c.add(n.R.Pos(), TypeMismatch)
	}
}

// call checks a keyword form against its entry, or a user function call
// by arity; arguments are checked in every case.
func (c *checker) call(n *Call) {
	f, ok := Lookup(n.Name)
	if ok && f.Unsupported == "" {
		if f.NeedsContext != 0 && c.ctx&f.NeedsContext == 0 {
			c.add(n.P, NoMeaning)
		}
		if len(n.Args) < len(f.Args) || !f.Variadic && len(n.Args) > len(f.Args) {
			c.add(n.P, ArityMismatch)
			c.args(n.Args, nil, false)
			return
		}
		c.args(n.Args, f.Args, n.Name == "exists" || n.Name == "config-option")
		return
	}
	if arity, user := c.funcs[strings.ToLower(n.Name)]; user {
		if arity != len(n.Args) {
			c.add(n.P, UserArity)
		}
	} else if ok {
		c.add(n.P, Unsupported)
	} else {
		c.add(n.P, UnknownFunction)
	}
	c.args(n.Args, nil, false)
}

// option reports an option name the resolver does not know.
func (c *checker) option(n *OptionRef) {
	if c.reg != nil {
		if _, ok := c.reg.Option(n.Space, n.Name); !ok {
			c.add(n.P, UnknownOption)
		}
	}
}

// args checks each argument against types. With nameOnly (the operand of
// `exists` and `config-option`, which names an option rather than reading
// it) an option reference gets only its name checked.
// Past the end of types the last one repeats; with no types every
// argument is Any.
func (c *checker) args(args []Node, types []Type, nameOnly bool) {
	for i, x := range args {
		t := Any
		if len(types) > 0 {
			t = types[min(i, len(types)-1)]
		}
		if o, ok := x.(*OptionRef); ok && nameOnly {
			c.option(o)
			continue
		}
		c.node(x, t)
	}
}
