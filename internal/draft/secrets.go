package draft

import (
	"maps"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/live"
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

// keySecrets maps the path of each key of m, at any depth, to its secret
// (live.KeySecrets).
func keySecrets(m *model.Model) map[string]string { return live.KeySecrets(m) }

// CachedIDs returns the IDs of the revisions in the pipeline's snapshot
// cache, sorted. It is for tests of Retain.
func (p *Pipeline) CachedIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Sorted(maps.Keys(p.snaps))
}
