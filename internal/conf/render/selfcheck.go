package render

import (
	"fmt"

	"github.com/oraclepython/mooring/internal/conf/equiv"
	"github.com/oraclepython/mooring/internal/conf/model"
	// SelfCheck re-imports through model.FromFile, which needs the
	// semantic Analyzer registered (controller ruling 6).
	_ "github.com/oraclepython/mooring/internal/conf/semantic"
)

// renderHook, when non-nil, rewrites the rendered bytes before SelfCheck
// re-imports them. It exists only so a test can simulate a renderer bug;
// production code never sets it.
var renderHook func([]byte) []byte

// SelfCheck renders m, parses and imports the result again, and requires
// the re-imported model to equal m. It returns the rendered bytes on
// success. Any failure is an error naming at most the first changed path
// and its kind: never values, source text or secrets.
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
		return nil, fmt.Errorf("render self-check: re-import: %w", err)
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
