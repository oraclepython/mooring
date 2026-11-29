package draft

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/validate"
)

// CommentPlace is one comment of a model: its anchor, position and text.
type CommentPlace struct {
	Anchor, Position, Text string
}

// modelPlaces is the default CommentPlaces: model paths and kinds.
func modelPlaces(m *model.Model) []CommentPlace {
	var out []CommentPlace
	for _, a := range model.CommentAnchors(m) {
		out = append(out, CommentPlace{a.Path, a.Kind.String(), a.Text})
	}
	return out
}

// commentCheck refuses (422 anchor_moved) a result m whose re-import again
// holds a comment at another anchor or position, naming where it lands or
// saying explicitly that it lands nowhere. Messages never quote a comment.
func (p *Pipeline) commentCheck(m, again *model.Model) error {
	places := p.CommentPlaces
	if places == nil {
		places = modelPlaces
	}
	got := places(again)
	var lost []CommentPlace
	for _, c := range places(m) {
		if i := slices.Index(got, c); i >= 0 {
			got = slices.Delete(got, i, i+1)
		} else {
			lost = append(lost, c)
		}
	}
	var msg string
	switch {
	case len(lost) == 0 && len(got) == 0:
		return nil
	case len(lost) == 0:
		msg = fmt.Sprintf("a comment would re-read at %s (%s), where the draft holds no such comment", got[0].Anchor, got[0].Position)
	default:
		l := lost[0]
		if i := slices.IndexFunc(got, func(c CommentPlace) bool { return c.Text == l.Text }); i >= 0 {
			msg = fmt.Sprintf("the comment at %s (%s) would re-read at %s (%s)", l.Anchor, l.Position, got[i].Anchor, got[i].Position)
		} else {
			msg = fmt.Sprintf("the comment at %s (%s) would re-read at no anchor: it would be lost", l.Anchor, l.Position)
		}
	}
	return &Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "comments", Code: CodeAnchorMoved, Message: msg}}}
}
