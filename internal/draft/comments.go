package draft

import (
	"fmt"
	"net/http"
	"slices"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/validate"
)

// CommentPlace is one comment of a model: its anchor, position and text,
// and the id the API names it by ("" when there is none). Places are
// compared without the id; refusals name a comment by its id, never by its
// text.
type CommentPlace struct {
	Anchor, Position, Text, ID string
}

// modelPlaces is the default CommentPlaces: model paths and kinds.
func modelPlaces(m *model.Model) []CommentPlace {
	var out []CommentPlace
	for _, a := range model.CommentAnchors(m) {
		out = append(out, CommentPlace{Anchor: a.Path, Position: a.Kind.String(), Text: a.Text})
	}
	return out
}

// commentCheck refuses (422 anchor_moved) a result m whose re-import again
// holds a comment at another anchor or position, naming where it lands or
// saying explicitly that it lands nowhere. A message names the comment by
// its id (so the operator can PATCH or DELETE it), never by its text.
//
// The renderer writes an id marker for every entity but the unmarked kinds
// (render.HasMarker), so only those draw fresh ids on re-import: again's
// unmarked entities first take the IDs of m's at the same paths, so that a
// "group:<id>" or "block:<id>" anchor compares (render.Compare then
// requires the same structure, so a path names the same item in both).
// Marked entities keep what the re-import read, so a lost marker still
// fails render.IDsRecovered.
func (p *Pipeline) commentCheck(m, again *model.Model) error {
	ids := map[string]string{}
	for _, x := range model.MooringIDs(m) {
		ids[x.Path] = *x.ID
	}
	for _, x := range model.MooringIDs(again) {
		if render.HasMarker(x.Item) {
			continue
		}
		if id, ok := ids[x.Path]; ok {
			*x.ID = id
		}
	}
	places := p.CommentPlaces
	if places == nil {
		places = modelPlaces
	}
	got := places(again)
	same := func(c CommentPlace) func(CommentPlace) bool {
		return func(g CommentPlace) bool { return g.Anchor == c.Anchor && g.Position == c.Position && g.Text == c.Text }
	}
	var lost []CommentPlace
	for _, c := range places(m) {
		if i := slices.IndexFunc(got, same(c)); i >= 0 {
			got = slices.Delete(got, i, i+1)
		} else {
			lost = append(lost, c)
		}
	}
	var msg string
	status, code := http.StatusUnprocessableEntity, CodeAnchorMoved
	switch {
	case len(lost) == 0 && len(got) == 0:
		return nil
	case len(lost) == 0:
		msg = fmt.Sprintf("a comment would re-read at %s (%s), where the draft holds no such comment", got[0].Anchor, got[0].Position)
	default:
		l := lost[0]
		what := "the comment"
		if l.ID != "" {
			what += " " + l.ID
		}
		if i := slices.IndexFunc(got, func(c CommentPlace) bool { return c.Text == l.Text }); i >= 0 {
			msg = fmt.Sprintf("%s at %s (%s) would re-read at %s (%s)", what, l.Anchor, l.Position, got[i].Anchor, got[i].Position)
		} else {
			msg = fmt.Sprintf("%s at %s (%s) would re-read at no anchor: it would be lost", what, l.Anchor, l.Position)
			// Only a renderer defect loses a comment (D4, D6): it stays visible
			// as an internal error.
			status, code = http.StatusInternalServerError, CodeSelfCheck
		}
	}
	return &Refusal{Status: status, Errors: validate.Errors{{Path: "comments", Code: code, Message: msg}}}
}
