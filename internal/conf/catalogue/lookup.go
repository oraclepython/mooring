package catalogue

import (
	"fmt"
	"sort"
	"strings"
)

type regKey struct {
	keyword string
	form    Form
}

var registry = map[regKey]*Entry{}

// register adds entries to the registry; a duplicate Keyword+Form panics.
func register(es ...*Entry) {
	for _, e := range es {
		k := regKey{e.Keyword, e.Form}
		if _, dup := registry[k]; dup {
			panic(fmt.Sprintf("catalogue: duplicate entry %q (form %d)", e.Keyword, e.Form))
		}
		registry[k] = e
	}
}

// Lookup finds the entry of the requested form (block=true selects Block)
// whose keyword is the longest prefix of words. It returns the entry and the
// number of words matched.
func Lookup(words []string, block bool) (*Entry, int, bool) {
	form := Statement
	if block {
		form = Block
	}
	lw := make([]string, len(words))
	for i, w := range words {
		lw[i] = strings.ToLower(w) // dhcpd matches keywords case-insensitively (common/conflex.c intern)
	}
	for n := len(lw); n > 0; n-- {
		if e, ok := registry[regKey{strings.Join(lw[:n], " "), form}]; ok {
			return e, n, true
		}
	}
	return nil, 0, false
}

// Entries returns all entries ordered by keyword, then form.
func Entries() []*Entry {
	out := make([]*Entry, 0, len(registry))
	for _, e := range registry {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Keyword != out[j].Keyword {
			return out[i].Keyword < out[j].Keyword
		}
		return out[i].Form < out[j].Form
	})
	return out
}
