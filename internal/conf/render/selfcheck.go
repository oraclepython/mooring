package render

import (
	"errors"
	"fmt"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/pos"
	// SelfCheck re-imports through model.FromFile, which needs the
	// semantic Analyzer registered (controller ruling 6).
	_ "github.com/oraclepython/mooring/internal/conf/semantic"
)

// ErrReimport marks a SelfCheck failure where the importer refuses the
// rendered result: the model itself is one dhcpd.conf cannot hold (a value,
// definition or order the checker refuses), not a renderer defect.
var ErrReimport = errors.New("render self-check: the rendered result does not import")

// renderHook, when non-nil, rewrites the rendered bytes before SelfCheck
// re-imports them. It exists only so a test can simulate a renderer bug;
// production code never sets it.
var renderHook func([]byte) []byte

// SetRenderHook installs a test-only corruption of the rendered bytes seen
// by Reimport (and so SelfCheck) and returns a function that removes it.
// Production code never calls it.
func SetRenderHook(h func([]byte) []byte) (restore func()) {
	old := renderHook
	renderHook = h
	return func() { renderHook = old }
}

// SelfCheck renders m, parses and imports the result again, and requires
// the re-imported model to equal m. It returns the rendered bytes on
// success. Any failure is an error naming at most the first changed path
// and its kind: never values, source text or secrets. A refusal of the
// re-import wraps ErrReimport and names the refused check (or the semantic
// check and key path), never the rendered line and column. It is Reimport
// followed by Compare.
func SelfCheck(m *model.Model) ([]byte, error) {
	out, again, err := Reimport(m)
	if err != nil {
		return nil, err
	}
	if err := Compare(m, again); err != nil {
		return nil, err
	}
	return out, nil
}

// Reimport renders m and imports the result again, returning the rendered
// bytes and the re-imported model. Its errors are SelfCheck's: a refused
// re-import wraps ErrReimport.
func Reimport(m *model.Model) ([]byte, *model.Model, error) {
	out, err := Render(m)
	if err != nil {
		return nil, nil, fmt.Errorf("render self-check: %w", err)
	}
	if renderHook != nil {
		out = renderHook(out)
	}
	again, _, err := model.FromFile(string(out))
	if err != nil {
		return nil, nil, reimportError(err)
	}
	return out, again, nil
}

// Compare requires again (m re-imported by Reimport) to equal m; the error
// names at most the first changed path and its kind.
func Compare(m, again *model.Model) error {
	ch, err := equiv.Diff(m, again)
	if err != nil {
		return fmt.Errorf("render self-check: %w", err)
	}
	if len(ch) > 0 {
		return fmt.Errorf("render self-check: %d change(s), first at %s (%s)", len(ch), ch[0].Path, ch[0].Kind)
	}
	return IDsRecovered(m, again)
}

// IDsRecovered requires every entity of m rendered with a marker to have
// the same id in again (m re-imported) at the same anchor path. The error
// names the path only, never an id.
func IDsRecovered(m, again *model.Model) error {
	got := map[string]string{}
	for _, x := range model.MooringIDs(again) {
		got[x.Path] = *x.ID
	}
	for _, x := range model.MooringIDs(m) {
		if *x.ID == "" || !HasMarker(x.Item) {
			continue
		}
		if got[x.Path] != *x.ID {
			return fmt.Errorf("render self-check: %s: id not recovered", x.Path)
		}
	}
	return nil
}

// HasMarker reports whether the renderer writes a mooring-id marker for the
// entity it (an item of model.MooringIDs). Entities without one cannot
// carry their id through a re-import.
func HasMarker(it any) bool {
	switch it := it.(type) {
	case *model.OptionSpace, *model.OptionDefinition:
		return false
	case *model.Subclass:
		return subclassBlock(it)
	}
	return true
}

// reimportError wraps ErrReimport with the reason the importer gave,
// dropping the rendered position: a *pos.Error gives its message, a
// *model.SemanticError its check and key path.
func reimportError(err error) error {
	reason := "import refused"
	var pe *pos.Error
	var se *model.SemanticError
	switch {
	case errors.As(err, &se):
		reason = se.Error()
	case errors.As(err, &pe):
		reason = pe.Msg
	}
	return fmt.Errorf("%w: %s", ErrReimport, reason)
}

// CompareStructure is Compare without the comment changes: it requires again
// to equal m in everything but comment text and position, so a structural
// render defect is named as such before the comment check looks at anchors.
// The error names at most the first structural path and its kind.
func CompareStructure(m, again *model.Model) error {
	ch, err := equiv.Diff(m, again)
	if err != nil {
		return fmt.Errorf("render self-check: %w", err)
	}
	var n int
	var first equiv.Change
	for _, c := range ch {
		if isCommentPath(c.Path) {
			continue
		}
		if n == 0 {
			first = c
		}
		n++
	}
	if n > 0 {
		return fmt.Errorf("render self-check: %d structural change(s), first at %s (%s)", n, first.Path, first.Kind)
	}
	return nil
}

// isCommentPath reports whether a change path is a comment change: a
// /comment(<kind>) tail, or a FreeComment item as the last segment.
func isCommentPath(p string) bool {
	if strings.HasSuffix(p, ")") && strings.Contains(p[strings.LastIndex(p, "/"):], "/comment(") {
		return true
	}
	last := p[strings.LastIndex(p, "/")+1:]
	return strings.HasPrefix(last, "FreeComment")
}
