package draft

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// SecretChanges returns the paths ("Global/Key(NAME)#N/secret",
// "Global/Group#0/Key(NAME)#0/secret": model.CommentAnchors' key paths) of
// the key secrets, at any depth, that differ between the unmasked base and
// head, for a key present in both. It never returns a value. A key added or
// removed is already shown by the semantic diff.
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

// EffectSecretChanged: a key's secret differs between base and head; the
// Effect's Subject is the secret's path (SecretChanges), Old and New empty.
const EffectSecretChanged EffectKind = "secret-changed"

// SecretEffects is SecretChanges as effects, one per changed secret: Key
// "secret", no values.
func SecretEffects(base, head *model.Model) []Effect {
	var out []Effect
	for _, p := range SecretChanges(base, head) {
		out = append(out, Effect{Subject: p, Key: "secret", Kind: EffectSecretChanged})
	}
	return out
}

// keySecrets maps the path of each key of m, at any depth, to its secret.
func keySecrets(m *model.Model) map[string]string {
	out := map[string]string{}
	if m != nil && m.Global != nil {
		secretsIn(reflect.ValueOf(m.Global), "Global", out)
	}
	return out
}

// secretsIn adds the keys of the region v (a pointer to a struct), whose
// path is path, and of the regions below it, as model.CommentAnchors walks
// them (Body, Elsifs, Else).
func secretsIn(v reflect.Value, path string, out map[string]string) {
	v = reflect.Indirect(v)
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return
	}
	if k, ok := v.Addr().Interface().(*model.Key); ok {
		for _, ki := range k.Body {
			if p, ok := ki.(*model.Param); ok && p.Name == "secret" && len(p.Args) == 1 {
				if s, ok := p.Args[0].(model.Secret); ok {
					out[path] = s.Reveal()
				}
			}
		}
		return
	}
	if f := v.FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
		seen := map[string]int{}
		for i := range f.Len() {
			it := f.Index(i).Elem()
			if it.Kind() != reflect.Pointer || it.IsNil() {
				continue
			}
			seg := model.Segment(it.Interface())
			n := seen[seg]
			seen[seg]++
			secretsIn(it, fmt.Sprintf("%s/%s#%d", path, seg, n), out)
		}
	}
	if f := v.FieldByName("Elsifs"); f.IsValid() && f.Kind() == reflect.Slice {
		for i := range f.Len() {
			secretsIn(f.Index(i), fmt.Sprintf("%s/Elsif#%d", path, i), out)
		}
	}
	if f := v.FieldByName("Else"); f.IsValid() && f.Kind() == reflect.Pointer && !f.IsNil() {
		secretsIn(f, path+"/Else", out)
	}
}

// CachedIDs returns the IDs of the revisions in the pipeline's snapshot
// cache, sorted. It is for tests of Retain.
func (p *Pipeline) CachedIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(maps.Keys(p.snaps))
}
