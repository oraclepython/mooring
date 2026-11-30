// Package live reads the live dhcpd.conf and compares it with a revision's
// rendering or model. It is shared by the API (GET /v1/live, GET
// /v1/drift, adopt) and the deployment pipeline's drift check, and imports
// neither.
package live

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// DefaultMax is the size limit Read applies when max is not above 0.
const DefaultMax int64 = 4 << 20

// ReadError is a live file that could not be read. Why completes the
// sentence "the live file <Path> ..."; neither field ever holds the file's
// content.
type ReadError struct {
	// Path is the live file's path.
	Path string
	// Why is the reason, such as "does not exist".
	Why string
}

// Error is "live: the live file <Path> <Why>".
func (e *ReadError) Error() string { return "live: the live file " + e.Path + " " + e.Why }

// Read reads the live file at path, at most max bytes (DefaultMax when max
// is not above 0). It returns a *ReadError when the file is missing,
// unreadable, larger than max or empty (whitespace only).
func Read(path string, max int64) ([]byte, error) {
	if max <= 0 {
		max = DefaultMax
	}
	fail := func(why string) error { return &ReadError{Path: path, Why: why} }
	f, err := os.Open(path)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, fail("does not exist")
		case errors.Is(err, os.ErrPermission):
			return nil, fail("is not readable (permission denied)")
		}
		return nil, fail("cannot be opened")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, fail("cannot be read")
	}
	if int64(len(b)) > max {
		return nil, fail("is larger than the request body limit")
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, fail("is empty")
	}
	return b, nil
}

// RenderedEqual reports whether live is byte for byte the rendering of m:
// GET /v1/live's and GET /v1/drift's rendered_equal. Drift itself is
// SemanticallyEqual.
func RenderedEqual(m *model.Model, live []byte) (bool, error) {
	out, err := render.Render(m)
	if err != nil {
		return false, err
	}
	return bytes.Equal(out, live), nil
}

// SemanticallyEqual reports whether the live file liveBytes is the model
// base, whatever its layout: the file imports (model.FromFile), equiv.Diff
// from base to it is empty, comments included, and every key secret is the
// same (equiv.Diff alone may compare secrets only through their masked
// form, so they are compared here too). It is the drift rule of GET
// /v1/drift and of the deployment and restore checks. parseErr is the
// importer's refusal of the file (equal is then false), or a failure to
// compare the models; it never holds the file's text.
func SemanticallyEqual(base *model.Model, liveBytes []byte) (equal bool, parseErr error) {
	m, _, err := model.FromFile(string(liveBytes))
	if err != nil {
		return false, err
	}
	return ModelsEqual(base, m)
}

// ModelsEqual is SemanticallyEqual for a live file already imported as m,
// for a caller that needs m too and must not import the file twice.
func ModelsEqual(base, m *model.Model) (bool, error) {
	cs, err := equiv.Diff(base, m)
	if err != nil {
		return false, fmt.Errorf("live: diff: %w", err)
	}
	return len(cs) == 0 && maps.Equal(KeySecrets(base), KeySecrets(m)), nil
}

// KeySecrets maps the path of each key of m, at any depth, to its secret
// (KeySecretList).
func KeySecrets(m *model.Model) map[string]string {
	out := map[string]string{}
	for _, k := range KeySecretList(m) {
		out[k.Path] = k.Secret
	}
	return out
}

// KeySecret is a key of a model with a secret: its path (as
// model.CommentAnchors spells it), its name as declared and its secret.
type KeySecret struct {
	Path, Name, Secret string
}

// KeySecretList lists the keys of m that have a secret, at any depth, in
// model order.
func KeySecretList(m *model.Model) []KeySecret {
	var out []KeySecret
	if m != nil && m.Global != nil {
		secretsIn(reflect.ValueOf(m.Global), "Global", &out)
	}
	return out
}

// secretsIn adds the keys of the region v (a pointer to a struct), whose
// path is path, and of the regions below it, as model.CommentAnchors walks
// them (Body, Elsifs, Else).
func secretsIn(v reflect.Value, path string, out *[]KeySecret) {
	v = reflect.Indirect(v)
	if !v.IsValid() || v.Kind() != reflect.Struct {
		return
	}
	if k, ok := v.Addr().Interface().(*model.Key); ok {
		for _, ki := range k.Body {
			if p, ok := ki.(*model.Param); ok && p.Name == "secret" && len(p.Args) == 1 {
				if s, ok := p.Args[0].(model.Secret); ok {
					*out = append(*out, KeySecret{path, k.Name, s.Reveal()})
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
