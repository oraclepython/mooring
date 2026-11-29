package render

import (
	"errors"
	"fmt"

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

// SelfCheck renders m, parses and imports the result again, and requires
// the re-imported model to equal m. It returns the rendered bytes on
// success. Any failure is an error naming at most the first changed path
// and its kind: never values, source text or secrets. A refusal of the
// re-import wraps ErrReimport and names the refused check (or the semantic
// check and key path), never the rendered line and column.
func SelfCheck(m *model.Model) ([]byte, error) {
	out, err := Render(m)
	if err != nil {
		return nil, fmt.Errorf("render self-check: %w", err)
	}
	if renderHook != nil {
		out = renderHook(out)
	}
	again, _, err := model.FromFile(string(out))
	if err != nil {
		return nil, reimportError(err)
	}
	ch, err := equiv.Diff(m, again)
	if err != nil {
		return nil, fmt.Errorf("render self-check: %w", err)
	}
	if len(ch) > 0 {
		return nil, fmt.Errorf("render self-check: %d change(s), first at %s (%s)", len(ch), ch[0].Path, ch[0].Kind)
	}
	return out, nil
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
