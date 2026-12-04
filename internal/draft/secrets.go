package draft

import (
	"maps"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/live"
)

// SecretChanges returns the paths ("Global/Key(NAME)#N/secret",
// "Global/Group#0/Key(NAME)#0/secret": model.CommentAnchors' key paths, as
// in head) of the key secrets, at any depth, that differ between the
// unmasked base and head, for a key present in both. Keys pair by name,
// ASCII case folded as dhcpd compares them (the n-th declaration of a
// name with the n-th), not by path, so a group added or removed above a
// key does not hide its rotation. It never returns a value. A key added or
// removed is already shown by the semantic diff.
func SecretChanges(base, head *model.Model) []string {
	b := map[string][]string{}
	for _, k := range live.KeySecretList(base) {
		id := foldKey(k.Name)
		b[id] = append(b[id], k.Secret)
	}
	seen := map[string]int{}
	var out []string
	for _, k := range live.KeySecretList(head) {
		id := foldKey(k.Name)
		// Ordinal pairing: the API refuses a second key of a name, but an
		// imported file may declare one name several times (in different
		// scopes or branches). Then the n-th of base pairs with the n-th of
		// head in model order, so a reorder of those duplicates, or a delete
		// of an earlier one, can report (or hide) a change on the wrong
		// declaration. Only the paths are reported, never a value.
		n := seen[id]
		seen[id]++
		if n < len(b[id]) && b[id][n] != k.Secret {
			out = append(out, k.Path+"/secret")
		}
	}
	slices.Sort(out)
	return out
}

// foldKey is a key name as dhcpd compares it: ASCII case folded
// (omapip/auth.c do_case_hash).
func foldKey(name string) string {
	b := []byte(name)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// EffectSecretChanged: a key's secret differs between base and head; the
// Effect's Subject is the secret's path (SecretChanges), Old and New empty.
const EffectSecretChanged EffectKind = "secret-changed"

// SecretEffects is SecretChanges as effects, one per changed secret: Key
// "secret", no values.
func SecretEffects(base, head *model.Model) []Effect {
	var out []Effect
	for _, p := range SecretChanges(base, head) {
		id, _ := model.EntityAt(head, p) // the key holding the secret
		out = append(out, Effect{ID: id, Subject: p, Key: "secret", Kind: EffectSecretChanged})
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
