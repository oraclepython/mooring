package draft

import (
	"errors"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/pos"
)

// ParseErrorText describes why the importer refused a file: the check ID and
// key path of a semantic refusal, or the line, column and fixed message of
// a syntax error. Never the text of any line.
func ParseErrorText(err error) string {
	var se *model.SemanticError
	var pe *pos.Error
	switch {
	case errors.As(err, &se):
		return se.Error()
	case errors.As(err, &pe):
		return pe.Error()
	}
	return "unparseable"
}

// MaskedSemanticDiff is the semantic diff of two models with secrets masked,
// plus one secret-changed entry per key whose secret differs.
func MaskedSemanticDiff(base, head *model.Model) ([]map[string]string, error) {
	mb, err := base.Masked()
	if err != nil {
		return nil, err
	}
	mh, err := head.Masked()
	if err != nil {
		return nil, err
	}
	sem, err := semanticView(mb, mh)
	if err != nil {
		return nil, err
	}
	for _, p := range SecretChanges(base, head) {
		sem = append(sem, map[string]string{"path": p, "kind": "secret-changed"})
	}
	return sem, nil
}

func semanticView(base, head *model.Model) ([]map[string]string, error) {
	cs, err := SemanticDiff(base, head)
	if err != nil {
		return nil, err
	}
	out := []map[string]string{}
	for _, c := range cs {
		out = append(out, map[string]string{"path": c.Path, "kind": c.Kind.String(), "old": c.Old, "new": c.New})
	}
	return out, nil
}
