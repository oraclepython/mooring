// Package webui embeds the built web UI and serves it as a single-page app.
package webui

import (
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

// dist holds the built SvelteKit output (empty but for .gitkeep in a plain
// checkout); placeholder.html is served when dist has no index.html.
//
//go:embed all:dist placeholder.html
var embedded embed.FS

// Handler serves the embedded web UI from dist/, or placeholder.html when
// dist/index.html is absent. A path with no matching file serves the index
// (single-page-app fallback, status 200); directories are never listed. Every
// response carries the security headers, and the index is sent with
// Cache-Control: no-cache. The CSP allows each inline script of the served
// index by sha256 hash.
func Handler() http.Handler { return handler(embedded) }

// handler takes a root FS holding dist/ and placeholder.html.
func handler(root fs.FS) http.Handler {
	var (
		fsys  fs.FS
		index []byte
	)
	if b, err := fs.ReadFile(root, "dist/index.html"); err == nil {
		index = b
		fsys, _ = fs.Sub(root, "dist")
	} else {
		index, _ = fs.ReadFile(root, "placeholder.html")
		fsys = fakeEmpty{}
	}
	csp := "default-src 'self'; script-src 'self'" + inlineScriptHashes(index) + "; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"
	files := http.FileServerFS(fsys)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")

		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name != "" && name != "index.html" {
			if fi, err := fs.Stat(fsys, name); err == nil && fi.Mode().IsRegular() {
				files.ServeHTTP(w, r)
				return
			}
		}
		if index == nil {
			http.Error(w, "web UI not available", http.StatusNotFound)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Cache-Control", "no-cache")
		if r.Method != http.MethodHead {
			_, _ = w.Write(index)
		}
	})
}

// fakeEmpty is an FS with no files (the placeholder has no assets).
type fakeEmpty struct{}

func (fakeEmpty) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}

var (
	scriptOpen = regexp.MustCompile(`(?i)<script(\s[^>]*)?>`)
	srcAttr    = regexp.MustCompile(`(?i)\ssrc\s*=`)
	scriptEnd  = regexp.MustCompile(`(?i)</script>`)
)

// inlineScriptHashes returns " 'sha256-…'" for each <script> element of the
// index that has no src attribute, hashing the exact text up to the next
// </script>. It is a plain scan, not an HTML parser: it assumes the
// well-formed output of the SvelteKit build (no "<script" inside comments or
// attribute values).
func inlineScriptHashes(index []byte) string {
	s := string(index)
	var out strings.Builder
	for {
		loc := scriptOpen.FindStringIndex(s)
		if loc == nil {
			break
		}
		tag := s[loc[0]:loc[1]]
		rest := s[loc[1]:]
		endLoc := scriptEnd.FindStringIndex(rest) // on the original text: no lowered copy, no shifted offsets
		if endLoc == nil {
			break
		}
		end := endLoc[0]
		if !srcAttr.MatchString(tag) {
			sum := sha256.Sum256([]byte(rest[:end]))
			out.WriteString(" 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'")
		}
		s = rest[endLoc[1]:]
	}
	return out.String()
}
