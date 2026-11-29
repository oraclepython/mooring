package draft

import (
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
)

// TestCommentCheckMessages: every refusal names where the comment lands,
// or says explicitly that it lands nowhere. A moved or extra comment is a
// 422 anchor_moved; a lost one is a renderer defect, a 500 self_check (D6).
func TestCommentCheckMessages(t *testing.T) {
	a, b := &model.Model{}, &model.Model{}
	for _, tc := range []struct {
		before, after []CommentPlace
		want          string
		status        int
		code          string
	}{
		{[]CommentPlace{{"x", "before", "# c", "id1"}}, []CommentPlace{{"y", "section", "# c", "id9"}}, "the comment id1 at x (before) would re-read at y (section)", 422, CodeAnchorMoved},
		{nil, []CommentPlace{{"y", "section", "# c", "id9"}}, "would re-read at y (section), where the draft holds no such comment", 422, CodeAnchorMoved},
		{[]CommentPlace{{"x", "before", "# c", "id1"}}, nil, "the comment id1 at x (before) would re-read at no anchor: it would be lost", 500, CodeSelfCheck},
		// The ids of the draft and of the re-import may differ for the same comment.
		{[]CommentPlace{{"x", "before", "# c", "id1"}}, []CommentPlace{{"x", "before", "# c", "id2"}}, "", 0, ""},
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
		if !ok || ref.Status != tc.status || ref.Errors[0].Code != tc.code || !strings.Contains(ref.Errors[0].Message, tc.want) || strings.Contains(ref.Errors[0].Message, "# c") {
			t.Errorf("%v -> %v: %v, want %q", tc.before, tc.after, err, tc.want)
		}
	}
}
