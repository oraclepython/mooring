package draft

import (
	"fmt"
	"maps"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// SecretChanges returns the paths ("Global/Key(NAME)#N/secret") of the key
// secrets that differ between the unmasked base and head, for a key present
// in both. It never returns a value. A key added or removed is already shown
// by the semantic diff.
func SecretChanges(base, head *model.Model) []string {
	b, h := keySecrets(base), keySecrets(head)
	var out []string
	for _, k := range slices.Sorted(maps.Keys(b)) {
		if v, ok := h[k]; ok && v != b[k] {
			out = append(out, k+"/secret")
		}
	}
	return out
}

// keySecrets maps each global key's path to its secret.
func keySecrets(m *model.Model) map[string]string {
	out := map[string]string{}
	if m == nil || m.Global == nil {
		return out
	}
	seen := map[string]int{}
	for _, it := range m.Global.Body {
		k, ok := it.(*model.Key)
		if !ok {
			continue
		}
		path := fmt.Sprintf("Global/Key(%s)#%d", k.Name, seen[k.Name])
		seen[k.Name]++
		for _, ki := range k.Body {
			if p, ok := ki.(*model.Param); ok && p.Name == "secret" && len(p.Args) == 1 {
				if s, ok := p.Args[0].(model.Secret); ok {
					out[path] = s.Reveal()
				}
			}
		}
	}
	return out
}

// CachedIDs returns the IDs of the revisions in the pipeline's snapshot
// cache, sorted. It is for tests of Retain.
func (p *Pipeline) CachedIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(maps.Keys(p.snaps))
}
