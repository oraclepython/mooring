package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// commentFixture is a server with src imported (the ns10 fixture when src
// is "") and the comment, read and batch routes.
func commentFixture(t *testing.T, src string) (*fixture, string) {
	t.Helper()
	if src == "" {
		src = readFixture(t)
	}
	f, tag := hostFixture(t, src)
	f.srv.RegisterComments()
	f.srv.RegisterBatch()
	return f, tag
}

// cwrite runs one comment write and decodes its answer.
func (f *fixture) cwrite(t *testing.T, method, path, tag, body string) (int, map[string]any, string) {
	t.Helper()
	w := f.do(method, path, f.authHdr(), body, "If-Match", tag)
	var m map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &m)
	return w.Code, m, w.Header().Get("ETag")
}

type commentRow struct {
	ID       string `json:"id"`
	Anchor   string `json:"anchor"`
	Position string `json:"position"`
	Text     string `json:"text"`
	Label    string `json:"anchor_label"`
	ReadOnly bool   `json:"read_only"`
}

// listComments is GET /v1/comments (with query q, e.g. "?anchor=...").
func (f *fixture) listComments(t *testing.T, q string) []commentRow {
	t.Helper()
	w := f.do("GET", "/v1/comments"+q, f.authHdr(), "")
	if w.Code != 200 {
		t.Fatalf("GET /v1/comments%s: %d %s", q, w.Code, w.Body.String())
	}
	var out struct {
		Comments []commentRow `json:"comments"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Comments
}

// find returns the rows with text.
func find(rows []commentRow, text string) []commentRow {
	var out []commentRow
	for _, r := range rows {
		if r.Text == text {
			out = append(out, r)
		}
	}
	return out
}

// export is the rendered draft head.
func (f *fixture) export(t *testing.T) string {
	t.Helper()
	return string(render.StripMarkers([]byte(renderedRaw(t, f))))
}

func errCode(m map[string]any) string {
	errs, _ := m["errors"].([]any)
	if len(errs) == 0 {
		return ""
	}
	c, _ := errs[0].(map[string]any)["code"].(string)
	return c
}

func errMessage(m map[string]any) string {
	errs, _ := m["errors"].([]any)
	if len(errs) == 0 {
		return ""
	}
	c, _ := errs[0].(map[string]any)["message"].(string)
	return c
}

// TestCommentListAnchors: every ns10 comment is listed once with the
// anchor and position of leg-6b §3; ?anchor= filters.
func TestCommentListAnchors(t *testing.T) {
	f, _ := commentFixture(t, "")
	rows := f.listComments(t, "")
	if len(rows) != 8 {
		t.Fatalf("%d comments, want 8: %v", len(rows), rows)
	}
	want := map[string][2]string{
		"# comment 1": {"statement:global/ddns-updates on", "before"},
		"# comment 2": {"statement:global/allow bootp", "before"},
		"# comment 3": {"subnet:192.168.30.0_24", "section"},
		"# comment 4": {"subnet:192.168.40.0_24", "section"},
		"# comment 5": {"option:reservation:host040/domain-name-servers", "before"},
		"# comment 6": {"option:reservation:host041/domain-name-servers", "before"},
	}
	ids := map[string]bool{}
	for _, r := range rows {
		ids[r.ID] = true
		if w, ok := want[r.Text]; ok && (r.Label != w[0] || r.Position != w[1]) {
			t.Errorf("%s: %s %s, want %s %s", r.Text, r.Label, r.Position, w[0], w[1])
		}
		if r.ReadOnly || r.ID == "" {
			t.Errorf("%+v: want a writable comment with an id", r)
		}
	}
	if len(ids) != len(rows) {
		t.Errorf("ids not unique: %v", rows)
	}
	sub := f.listComments(t, "?anchor="+url.QueryEscape(f.at(t, "{subnet:192.168.30.0_24}")))
	if len(sub) != 2 || sub[0].Position != "section" || !strings.HasPrefix(sub[0].Text, "####") || sub[1].Text != "# comment 3" {
		t.Errorf("filtered: %v", sub)
	}
}

// TestCommentBeforeSectionHead: the leg 6a repro. A before comment on
// host001, the head of the WIRED section, is accepted, re-reads at the same
// anchor, and the section stays the subnet's.
func TestCommentBeforeSectionHead(t *testing.T) {
	f, tag := commentFixture(t, "")
	code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, `{"anchor":"{host:host001}","position":"before","text":"# printer"}`))
	if code != 201 {
		t.Fatalf("POST: %d %v", code, m)
	}
	if m["anchor_label"] != "reservation:host001" || m["position"] != "before" || m["text"] != "# printer" || m["id"] == "" {
		t.Errorf("answer %v", m)
	}
	rows := f.listComments(t, "")
	if got := find(rows, "# printer"); len(got) != 1 || got[0].Label != "reservation:host001" || got[0].Position != "before" || got[0].ID != m["id"] {
		t.Errorf("listed as %v", got)
	}
	if got := find(rows, "# comment 3"); len(got) != 1 || got[0].Label != "subnet:192.168.30.0_24" || got[0].Position != "section" {
		t.Errorf("section now %v", got)
	}
	if out := f.export(t); !strings.Contains(out, "# comment 3\n\n# printer\nhost host001\n") {
		t.Errorf("rendered layout:\n%s", out[:min(len(out), 3000)])
	}
}

// TestCommentPlacementRefused: a placement that would re-read elsewhere is
// a 422 naming the anchor it would land on, and changes nothing.
func TestCommentPlacementRefused(t *testing.T) {
	f, tag := commentFixture(t, "")
	for _, tc := range []struct{ body, lands string }{
		// A host's own section group is re-anchored to its subnet.
		{`{"anchor":"{host:host005}","position":"section","text":"####"}`, "subnet:192.168.30.0_24"},
		// A hashes-only before group on a host is a section heading.
		{`{"anchor":"{host:host005}","position":"before","text":"#####"}`, "subnet:192.168.30.0_24"},
	} {
		code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, tc.body))
		if code != 422 || errCode(m) != "anchor_moved" || !strings.Contains(errMessage(m), f.anchorFor(t, tc.lands)) {
			t.Errorf("%s: %d %v, want 422 anchor_moved naming %s", tc.body, code, m, tc.lands)
		}
		f.unchanged(t, tag)
	}
}

// TestCommentIDStable: a comment's id survives unrelated edits, including
// another comment added at the same anchor.
func TestCommentIDStable(t *testing.T) {
	f, tag := commentFixture(t, "")
	before := find(f.listComments(t, ""), "# comment 5")[0].ID
	code, _, tag := f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, `{"anchor":"option:{host:host040}/domain-name-servers","position":"inline","text":"# dns"}`))
	if code != 201 {
		t.Fatalf("POST: %d", code)
	}
	if code, _, _ := f.cwrite(t, "PUT", "/v1/global/options/ntp-servers", tag, `{"value":"192.168.10.2"}`); code != 200 {
		t.Fatalf("PUT option: %d", code)
	}
	if after := find(f.listComments(t, ""), "# comment 5")[0].ID; after != before {
		t.Errorf("id %s -> %s", before, after)
	}
}

// TestCommentIdenticalOrdinals: identical comments at one anchor get
// distinct ids; deleting one leaves the other.
func TestCommentIdenticalOrdinals(t *testing.T) {
	f, tag := commentFixture(t, "")
	var ids []string
	for range 2 {
		code, m, t2 := f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, `{"anchor":"{key:rndc-key}","position":"trailing","text":"# same"}`))
		if code != 201 {
			t.Fatalf("POST: %d %v", code, m)
		}
		ids, tag = append(ids, m["id"].(string)), t2
	}
	if ids[0] == ids[1] {
		t.Fatalf("identical comments share id %s", ids[0])
	}
	if code, _, _ := f.cwrite(t, "DELETE", "/v1/comments/"+ids[1], tag, ""); code != 200 {
		t.Fatalf("DELETE: %d", code)
	}
	if got := find(f.listComments(t, ""), "# same"); len(got) != 1 || got[0].ID != ids[0] {
		t.Errorf("after delete: %v", got)
	}
}

// TestCommentPatch: PATCH changes text (a new id), position and anchor;
// DELETE removes; an unknown id is a 404.
func TestCommentPatch(t *testing.T) {
	f, tag := commentFixture(t, "")
	id := find(f.listComments(t, ""), "# comment 1")[0].ID
	code, m, tag := f.cwrite(t, "PATCH", "/v1/comments/"+id, tag, `{"text":"# ddns on"}`)
	if code != 200 || m["text"] != "# ddns on" || m["anchor"] != "statement:global/ddns-updates on" || m["id"] == id {
		t.Fatalf("text: %d %v", code, m)
	}
	if w := f.do("GET", "/v1/comments/"+id, f.authHdr(), ""); w.Code != 404 {
		t.Errorf("old id: %d", w.Code)
	}
	id = m["id"].(string)
	code, m, tag = f.cwrite(t, "PATCH", "/v1/comments/"+id, tag, `{"position":"inline"}`)
	if code != 200 || m["position"] != "inline" {
		t.Fatalf("position: %d %v", code, m)
	}
	id = m["id"].(string)
	code, m, tag = f.cwrite(t, "PATCH", "/v1/comments/"+id, tag, f.at(t, `{"anchor":"{zone:wifi.example.net.}","position":"before"}`))
	if code != 200 || m["anchor_label"] != "zone:wifi.example.net." || m["position"] != "before" {
		t.Fatalf("anchor: %d %v", code, m)
	}
	if out := f.export(t); !strings.Contains(out, "# ddns on\nzone wifi.example.net.\n") || strings.Contains(out, "ddns-updates on; #") {
		t.Errorf("rendered:\n%s", out[:min(len(out), 2000)])
	}
	id = m["id"].(string)
	if code, _, _ := f.cwrite(t, "DELETE", "/v1/comments/"+id, tag, ""); code != 200 {
		t.Fatalf("DELETE: %d", code)
	}
	if got := find(f.listComments(t, ""), "# ddns on"); len(got) != 0 {
		t.Errorf("deleted comment still listed: %v", got)
	}
	if code, _, _ := f.cwrite(t, "DELETE", "/v1/comments/"+id, f.etagNow(t), ""); code != 404 {
		t.Errorf("DELETE again: %d", code)
	}
}

// TestCommentFreeGroups: a global comment is a free group at the end of
// the file; it can be edited and moved like any other.
func TestCommentFreeGroups(t *testing.T) {
	f, tag := commentFixture(t, "")
	code, m, tag := f.cwrite(t, "POST", "/v1/comments", tag, `{"anchor":"global","position":"before","text":"# end of file"}`)
	if code != 201 || m["anchor"] != "global" {
		t.Fatalf("POST: %d %v", code, m)
	}
	if out := f.export(t); !strings.HasSuffix(out, "}\n\n# end of file\n") {
		t.Errorf("rendered end:\n%s", out[max(0, len(out)-200):])
	}
	code, m, _ = f.cwrite(t, "PATCH", "/v1/comments/"+m["id"].(string), tag, f.at(t, `{"anchor":"{subnet:192.168.10.0_24}"}`))
	if code != 200 || m["anchor_label"] != "subnet:192.168.10.0_24" || m["position"] != "before" {
		t.Fatalf("move: %d %v", code, m)
	}
	if strings.HasSuffix(f.export(t), "# end of file\n") {
		t.Error("free group left behind")
	}
}

// TestCommentRequestRefusals: text, position, anchor and read-only field
// rules.
func TestCommentRequestRefusals(t *testing.T) {
	f, tag := commentFixture(t, "")
	for _, tc := range []struct {
		body string
		code int
		err  string
	}{
		{`{"anchor":"global","position":"before","text":"no hash"}`, 400, "invalid_value"},
		{`{"anchor":"global","position":"before","text":"# two\nlines"}`, 400, "invalid_value"},
		{`{"anchor":"global","position":"before","text":"# tab\there"}`, 400, "invalid_value"},
		{`{"anchor":"global","position":"interior","text":"# x"}`, 400, "invalid_value"},
		{`{"anchor":"global","position":"before"}`, 400, "required"},
		{`{"anchor":"global","position":"before","text":"# x","id":"abc"}`, 400, "read_only"},
		{`{"anchor":"global","position":"inline","text":"# x"}`, 422, "invalid_position"},
		{`{"anchor":"option:global/ntp-servers","position":"trailing","text":"# x"}`, 422, "invalid_position"},
		{`{"anchor":"{pool:192.168.30.0_24/192.168.30.151-192.168.30.253}","position":"section","text":"# x"}`, 422, "invalid_position"},
		{`{"anchor":"reservation:nosuch","position":"before","text":"# x"}`, 422, "unknown_anchor"},
		{`{"anchor":"statement:{key:rndc-key}/secret","position":"before","text":"# x"}`, 0, ""},
	} {
		code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, f.at(t, tc.body))
		if tc.code == 0 {
			if code != 201 {
				t.Errorf("%s: %d %v", tc.body, code, m)
			}
			continue
		}
		if code != tc.code || errCode(m) != tc.err {
			t.Errorf("%s: %d %s, want %d %s", tc.body, code, errCode(m), tc.code, tc.err)
		}
		f.unchanged(t, tag)
	}
}

const readOnlySrc = `subnet 10.0.0.0 netmask 255.255.255.0
{
}

group
{
	if option host-name = "a"
	{
		# in a branch
		default-lease-time 600;
	}
	host g1
	{
		fixed-address 10.0.0.5;
	}
}
`

// TestCommentBlockAnchors (was TestCommentReadOnlyRegions): a comment in a
// conditional is anchored by the block's ID (leg 7b), listed writable,
// and a write may target the block, its branch owner and its statements.
// A host inside the group is a reservation.
func TestCommentBlockAnchors(t *testing.T) {
	f, tag := commentFixture(t, readOnlySrc)
	rows := find(f.listComments(t, ""), "# in a branch")
	if len(rows) != 1 || !strings.HasPrefix(rows[0].Anchor, "statement:if=") ||
		!strings.HasPrefix(rows[0].Label, "statement:block:if=") ||
		!strings.HasSuffix(rows[0].Anchor, "/default-lease-time 600") || rows[0].ReadOnly {
		t.Fatalf("listed as %v", rows)
	}
	block := strings.TrimSuffix(strings.TrimPrefix(rows[0].Anchor, "statement:"), "/default-lease-time 600")
	code, m, et := f.cwrite(t, "PATCH", "/v1/comments/"+rows[0].ID, tag, `{"text":"# y"}`)
	if code != 200 {
		t.Fatalf("PATCH: %d %v", code, m)
	}
	code, m, et = f.cwrite(t, "POST", "/v1/comments", et, `{"anchor":"`+block+`","position":"before","text":"# on the block"}`)
	if code != 201 || !strings.Contains(f.export(t), "# on the block") {
		t.Fatalf("POST on the block: %d %v", code, m)
	}
	if code, m, _ := f.cwrite(t, "POST", "/v1/comments", et, `{"anchor":"path:Global/Group#0/If#0/Param(default-lease-time)#0","position":"inline","text":"# x"}`); code != 422 || errCode(m) != "unknown_anchor" {
		t.Errorf("old path anchor: %d %v", code, m)
	}
	if code, m, _ := f.cwrite(t, "POST", "/v1/comments", et, f.at(t, `{"anchor":"{host:g1}","position":"inline","text":"# grouped host"}`)); code != 201 {
		t.Errorf("comment on a grouped host: %d %v", code, m)
	}
}

// TestCommentBatch: comment writes are batch operations; patching one
// comment twice in a batch is refused.
func TestCommentBatch(t *testing.T) {
	f, tag := commentFixture(t, "")
	id := find(f.listComments(t, ""), "# comment 2")[0].ID
	code, m, _ := f.batch(t, tag, f.at(t, `[{"method":"POST","path":"/v1/comments","body":{"anchor":"{host:host001}","position":"before","text":"# a"}},`+
		`{"method":"PATCH","path":"/v1/comments/`+id+`","body":{"text":"# b"}}]`))
	if code != 200 {
		t.Fatalf("batch: %d %v", code, m)
	}
	rows := f.listComments(t, "")
	if len(find(rows, "# a")) != 1 || len(find(rows, "# b")) != 1 || len(find(rows, "# comment 2")) != 0 {
		t.Errorf("after batch: %v", rows)
	}
	id = find(rows, "# b")[0].ID
	code, m, _ = f.batch(t, f.etagNow(t), `[{"method":"PATCH","path":"/v1/comments/`+id+`","body":{"text":"# c"}},`+
		`{"method":"PATCH","path":"/v1/comments/`+id+`","body":{"text":"# d"}}]`)
	if code != 422 {
		t.Errorf("twice: %d %v", code, m)
	}
}

// TestNonCommentWriteMovingComment (D6): a write that is not a comment
// write but leaves a comment to re-read elsewhere is a 422 anchor_moved
// naming where it lands, not a 500. Deleting the subnet between a divider
// group and a host with a before comment makes the divider that host's
// section group.
func TestNonCommentWriteMovingComment(t *testing.T) {
	const src = "subnet 10.0.0.0 netmask 255.255.255.0\n{\n}\n\n####\n# X\n\nsubnet 10.0.1.0 netmask 255.255.255.0\n{\n}\n\n# note\nhost a\n{\n\tfixed-address 10.0.0.5;\n}\n"
	f, tag := commentFixture(t, src)
	f.srv.RegisterSubnets()
	lands := f.anchorFor(t, "subnet:10.0.0.0_24") + " (section)"
	code, m, _ := f.cwrite(t, "DELETE", f.at(t, "/v1/subnets/{subnet:10.0.1.0_24}"), tag, "")
	if code != 422 || errCode(m) != "anchor_moved" || !strings.Contains(errMessage(m), lands) {
		t.Errorf("DELETE: %d %v, want 422 anchor_moved naming subnet:10.0.0.0_24 (section)", code, m)
	}
	f.unchanged(t, tag)
	// The message names the moving comment by its id, never by its text.
	msg := errMessage(m)
	if strings.Contains(msg, "####") || strings.Contains(msg, "# X") || strings.Contains(msg, "# note") {
		t.Errorf("message quotes a comment: %s", msg)
	}
	named := false
	for _, c := range decodeObject(t, f.do("GET", "/v1/comments", f.authHdr(), ""))["comments"].([]any) {
		if id := c.(map[string]any)["id"].(string); strings.Contains(msg, "comment "+id+" at ") {
			named = true
		}
	}
	if !named {
		t.Errorf("message names no comment id of the head: %s", msg)
	}
}

// entityIDsSrc has a comment before a host, in a subnet's option line,
// before an if and in its else.
const entityIDsSrc = `subnet 10.0.0.0 netmask 255.255.255.0
{
	# on routers
	option routers 10.0.0.1;
}

# before a
host a
{
	fixed-address 10.0.0.5;
}

# before the if
if option host-name = "x"
{
	default-lease-time 600;
} else { # in else
	max-lease-time 1;
}
`

// TestCommentAnchorsByID: every owner is named by its id; anchor_label is
// the readable form; an old-form anchor is refused like any unknown one.
func TestCommentAnchorsByID(t *testing.T) {
	f, tag := commentFixture(t, entityIDsSrc)
	var hostID, subnetID, ifID string
	for _, x := range model.MooringIDs(headModel(t, f)) {
		switch n := x.Item.(type) {
		case *model.Host:
			hostID = n.ID
		case *model.Subnet:
			subnetID = n.ID
		case *model.If:
			ifID = n.ID
		}
	}
	want := map[string][3]string{ // text: anchor, label, position
		"# before a":      {hostID, "reservation:a", "before"},
		"# on routers":    {"option:" + subnetID + "/routers", "option:subnet:10.0.0.0_24/routers", "before"},
		"# before the if": {ifID, "block:" + ifID, "before"},
		"# in else":       {ifID + "/else", "block:" + ifID + "/else", "inline"},
	}
	rows := f.listComments(t, "")
	for text, w := range want {
		r := find(rows, text)
		if len(r) != 1 || r[0].Anchor != w[0] || r[0].Label != w[1] || r[0].Position != w[2] {
			t.Errorf("%s: %+v, want %v", text, r, w)
		}
	}
	code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, `{"anchor":"reservation:a","position":"before","text":"# x"}`)
	if code != 422 || errCode(m) != "unknown_anchor" {
		t.Errorf("old anchor: %d %v", code, m)
	}
	code, m, tag = f.cwrite(t, "POST", "/v1/comments", tag, `{"anchor":"`+hostID+`","position":"before","text":"# x"}`)
	if code != 201 {
		t.Errorf("anchor by id: %d %v", code, m)
	}
	if code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, `{"anchor":"`+hostID+`","anchor_label":"x","position":"before","text":"# y"}`); code != 400 || errCode(m) != "read_only" {
		t.Errorf("anchor_label: %d %v", code, m)
	}
}

// TestCommentIDSurvivesRename: a comment's id names its owner by id, so a
// rename leaves it unchanged.
func TestCommentIDSurvivesRename(t *testing.T) {
	f, tag := commentFixture(t, entityIDsSrc)
	before := find(f.listComments(t, ""), "# before a")
	if len(before) != 1 {
		t.Fatalf("%v", before)
	}
	hostID := idOf(t, f, "host:a")
	if code, m, _ := f.cwrite(t, "PATCH", "/v1/reservations/"+hostID, tag, `{"name":"b"}`); code != 200 {
		t.Fatalf("rename: %d %v", code, m)
	}
	after := find(f.listComments(t, ""), "# before a")
	if len(after) != 1 || after[0].ID != before[0].ID || after[0].Label != "reservation:b" {
		t.Errorf("before %+v after %+v", before, after)
	}
}

// TestReservedComment: marker-shaped text is reserved for entity ids.
func TestReservedComment(t *testing.T) {
	f, tag := commentFixture(t, entityIDsSrc)
	hostID := idOf(t, f, "host:a")
	for _, text := range []string{"# mooring-id: host=x", "#mooring-id:  y"} {
		code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, `{"anchor":"`+hostID+`","position":"before","text":"`+text+`"}`)
		if code != 400 || errCode(m) != "reserved_comment" || errPaths(m)[0] != "text reserved_comment" {
			t.Errorf("POST %q: %d %v", text, code, m)
		}
	}
	id := find(f.listComments(t, ""), "# before a")[0].ID
	code, m, _ := f.cwrite(t, "PATCH", "/v1/comments/"+id, tag, `{"text":"# mooring-id: host=x"}`)
	if code != 400 || errCode(m) != "reserved_comment" {
		t.Errorf("PATCH: %d %v", code, m)
	}
	if code, m, _ := f.cwrite(t, "POST", "/v1/comments", tag, `{"anchor":"`+hostID+`","position":"before","text":"# mooring-idea"}`); code != 201 {
		t.Errorf("not a marker: %d %v", code, m)
	}
}

// anchorFor is the id-form anchor of the item with readable label (an
// anchor_label), in the draft head.
func (f *fixture) anchorFor(t *testing.T, label string) string {
	t.Helper()
	var found []string
	for _, h := range holdersOf(headModel(t, f)) {
		if _, free := h.it.(*model.FreeComment); !free && h.label == label {
			found = append(found, h.anchorOf())
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d holders are labelled %q", len(found), label)
	}
	return found[0]
}
