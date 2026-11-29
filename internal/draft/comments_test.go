package draft

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// TestCommentCheckMessages: every anchor_moved refusal names where the
// comment lands, or says explicitly that it lands nowhere.
func TestCommentCheckMessages(t *testing.T) {
	a, b := &model.Model{}, &model.Model{}
	for _, tc := range []struct {
		before, after []CommentPlace
		want          string
	}{
		{[]CommentPlace{{"x", "before", "# c"}}, []CommentPlace{{"y", "section", "# c"}}, "the comment at x (before) would re-read at y (section)"},
		{nil, []CommentPlace{{"y", "section", "# c"}}, "would re-read at y (section), where the draft holds no such comment"},
		{[]CommentPlace{{"x", "before", "# c"}}, nil, "the comment at x (before) would re-read at no anchor: it would be lost"},
		{[]CommentPlace{{"x", "before", "# c"}}, []CommentPlace{{"x", "before", "# c"}}, ""},
	} {
		p := &Pipeline{CommentPlaces: func(m *model.Model) []CommentPlace {
			if m == a {
				return tc.before
			}
			return tc.after
		}}
		err := p.commentCheck(a, b)
		if tc.want == "" {
			if err != nil {
				t.Errorf("no move: %v", err)
			}
			continue
		}
		ref, ok := err.(*Refusal)
		if !ok || ref.Status != 422 || ref.Errors[0].Code != CodeAnchorMoved || !strings.Contains(ref.Errors[0].Message, tc.want) {
			t.Errorf("%v -> %v: %v, want %q", tc.before, tc.after, err, tc.want)
		}
	}
}
