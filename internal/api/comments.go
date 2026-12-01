package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// Comments (leg-6b design §3). A comment has an anchor (dhcpres §5.8), a
// position and its text:
//
//   - "global" for a top-level free comment group (position "before"; a
//     new one is a group of its own at the end of the file);
//   - "reservation:<host>", "subnet:<key>", "pool:<first range>",
//     "key:<name>", "zone:<name>", "shared-network:<name>", "group:<id>"
//     (the stable group ID), "class:<name>", "subclass:<class>/<data>"
//     (the data in its canonical form), "failover-peer:<name>",
//     "option_definition:<space.name>" and "option_space:<name>" for those
//     regions and declarations, wherever they are declared;
//   - "reservation:<host>/fixed-address" and "reservation:<host>/hardware"
//     for those host properties;
//   - "option:<owner>/<name>" and "statement:<owner>/<text>" for a line of
//     a region above (<owner> is its anchor); a statement's text is its
//     rendered text without ";", and in a key or zone its keyword alone, so
//     a secret is never part of an anchor;
//   - "block:<id>" for an if, switch, on or define (its block ID), and
//     "block:<id>/elsif/<n>", "block:<id>/else", "block:<id>/cases/<n>"
//     and "block:<id>/default" for a branch or switch label (a label takes
//     the position "before" only); "block:<id>[/branch]" is also the owner
//     of the option and statement anchors of the items in that body;
//   - "path:<model path>" (model.CommentAnchors' path) for a comment in a
//     region that has no endpoints (a pool without a range, a free comment
//     inside a region). These are listed read-only.
//
// The id is derived from anchor, position, text and the ordinal among
// identical comments at the anchor, so it stays stable across unrelated
// edits. A write, of a comment or not, is accepted only if the rendered
// file re-imports with every comment at the same anchor and position (the
// anchor rule, checked by the pipeline with commentPlaces): any other
// placement is a 422 anchor_moved naming the anchor it would land on.

// RegisterComments registers the comment routes.
func (s *Server) RegisterComments() {
	s.HandleFunc("GET /v1/comments", s.handleCommentList)
	s.HandleFunc("GET /v1/comments/{id}", s.handleCommentGet)
	s.registerWrites("/v1/comments")
}

// Comment positions; interior (a comment inside a statement's words) is
// listed but never set by a write.
const (
	posBefore   = "before"
	posInline   = "inline"
	posTrailing = "trailing"
	posSection  = "section"
	posInterior = "interior"
)

// anchorGlobal is the anchor of the top level.
const anchorGlobal = "global"

// The positions each kind of anchor takes on a write.
var (
	globalPositions = []string{posBefore}
	linePositions   = []string{posBefore, posInline}
	blockPositions  = []string{posBefore, posInline, posTrailing}
	headPositions   = []string{posBefore, posInline, posTrailing, posSection}
	writePositions  = map[string]model.CommentKind{posBefore: model.Before, posInline: model.Inline,
		posTrailing: model.Trailing, posSection: model.Section}
)

// positionOf is the position name of a model comment kind; a free comment
// is "before" at the global anchor.
func positionOf(k model.CommentKind) string {
	if k == model.Free {
		return posBefore
	}
	return k.String()
}

func commentPath(id string) string { return "/v1/comments/" + id }

// holder is one model struct that holds comments, with its anchor.
type holder struct {
	it any // pointer to a model struct with a Comments field, or *model.FreeComment
	// anchor is the holder's anchor; for a statement it is "" until
	// anchorOf renders the statement's text.
	anchor string
	prefix string                 // a statement's anchor up to its text
	text   func() (string, error) // a statement's text
	// positions are the positions a write may set; nil is read-only.
	positions []string
	path      string // the model path, for the read-only fallback
}

// anchorOf returns the holder's anchor, rendering a statement's text on
// first use; a statement without text falls back to its read-only path.
func (h *holder) anchorOf() string {
	if h.anchor == "" && h.text != nil {
		t, err := h.text()
		if err != nil || t == "" {
			h.anchor, h.positions = "path:"+h.path, nil
		} else {
			h.anchor = h.prefix + t
		}
	}
	return h.anchor
}

// commentsField is the Comments field of the model struct it points to,
// or nil.
func commentsField(it any) *[]model.Comment {
	v := reflect.ValueOf(it)
	if v.Kind() != reflect.Pointer || v.Elem().Kind() != reflect.Struct {
		return nil
	}
	f := v.Elem().FieldByName("Comments")
	if !f.IsValid() {
		return nil
	}
	cs, _ := f.Addr().Interface().(*[]model.Comment)
	return cs
}

// holdersOf lists every comment holder of m in model order (the order of
// model.CommentAnchors), the top level first.
func holdersOf(m *model.Model) []*holder {
	var defs []model.GlobalItem
	for _, it := range m.Global.Body {
		switch it.(type) {
		case *model.OptionDefinition, *model.OptionSpace:
			defs = append(defs, it)
		}
	}
	out := []*holder{{it: m.Global, anchor: anchorGlobal, positions: globalPositions, path: "Global"}}
	var walk func(rv reflect.Value, owner, path string)
	walk = func(rv reflect.Value, owner, path string) {
		region := rv.Interface()
		if f := rv.Elem().FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			seen := map[string]int{}
			sw, _ := region.(*model.Switch)
			cases := 0
			for i := range f.Len() {
				iv := f.Index(i).Elem()
				if iv.Kind() != reflect.Pointer || iv.Elem().Kind() != reflect.Struct {
					continue
				}
				seg := model.Segment(iv.Interface())
				n := seen[seg]
				seen[seg]++
				p := fmt.Sprintf("%s/%s#%d", path, seg, n)
				if sw != nil {
					// A switch label is its own branch: it owns the items
					// after it.
					label := ""
					switch iv.Interface().(type) {
					case *model.Case:
						label = "block:" + sw.ID + "/cases/" + strconv.Itoa(cases)
						cases++
					case *model.SwitchDefault:
						label = "block:" + sw.ID + "/default"
					}
					if label != "" {
						owner = label
						out = append(out, &holder{it: iv.Interface(), anchor: label, positions: []string{posBefore}, path: p})
						continue
					}
				}
				h, child := classify(region, owner, iv.Interface(), p, defs)
				out = append(out, h)
				walk(iv, child, p)
			}
		}
		iff, _ := region.(*model.If)
		if f := rv.Elem().FieldByName("Elsifs"); f.IsValid() && iff != nil {
			for i := range f.Len() {
				p := fmt.Sprintf("%s/Elsif#%d", path, i)
				a := "block:" + iff.ID + "/elsif/" + strconv.Itoa(i)
				out = append(out, &holder{it: f.Index(i).Interface(), anchor: a, positions: blockPositions, path: p})
				walk(f.Index(i), a, p)
			}
		}
		if f := rv.Elem().FieldByName("Else"); f.IsValid() && !f.IsNil() && iff != nil {
			p := path + "/Else"
			a := "block:" + iff.ID + "/else"
			out = append(out, &holder{it: f.Interface(), anchor: a, positions: blockPositions, path: p})
			walk(f, a, p)
		}
	}
	walk(reflect.ValueOf(m.Global), anchorGlobal, "Global")
	return out
}

// classify is the holder of item it, found at model path p in region,
// whose anchor is owner ("" for a region without endpoints), and the owner
// anchor of its own body.
func classify(region any, owner string, it any, p string, defs []model.GlobalItem) (*holder, string) {
	_, top := region.(*model.Global)
	h := &holder{it: it, path: p}
	switch n := it.(type) {
	case *model.FreeComment:
		if top {
			h.anchor, h.positions = anchorGlobal, globalPositions
			return h, ""
		}
	case *model.Host:
		h.anchor, h.positions = "reservation:"+n.Name, headPositions
		return h, h.anchor
	case *model.Subnet:
		h.anchor, h.positions = "subnet:"+subnetKey(n), headPositions
		return h, h.anchor
	case *model.Pool:
		if _, ok := region.(*model.Subnet); ok && poolKey(n) != "" {
			h.anchor, h.positions = "pool:"+poolKey(n), blockPositions
			return h, h.anchor
		}
	case *model.Key:
		h.anchor, h.positions = "key:"+n.Name, blockPositions
		return h, h.anchor
	case *model.Zone:
		h.anchor, h.positions = "zone:"+n.Name, blockPositions
		return h, h.anchor
	case *model.SharedNetwork:
		h.anchor, h.positions = "shared-network:"+n.Name, blockPositions
		return h, h.anchor
	case *model.Group:
		h.anchor, h.positions = "group:"+n.ID, blockPositions
		return h, h.anchor
	case *model.Class:
		h.anchor, h.positions = "class:"+string(n.Name), blockPositions
		return h, h.anchor
	case *model.Subclass:
		h.anchor, h.positions = "subclass:"+string(n.Class)+"/"+n.Data.Canonical(), blockPositions
		return h, h.anchor
	case *model.FailoverPeer:
		h.anchor, h.positions = "failover-peer:"+string(n.Name), blockPositions
		return h, h.anchor
	case *model.If, *model.Switch, *model.On, *model.Define:
		h.anchor, h.positions = "block:"+model.BlockID(n), blockPositions
		return h, h.anchor
	case *model.OptionDefinition:
		if top {
			h.anchor, h.positions = "option_definition:"+defKey(n), linePositions
			return h, ""
		}
	case *model.OptionSpace:
		if top {
			h.anchor, h.positions = "option_space:"+n.Name, linePositions
			return h, ""
		}
	}
	_, isRegion := reflect.TypeOf(it).Elem().FieldByName("Body")
	if owner == "" || isRegion || commentsField(it) == nil {
		h.anchor = "path:" + p
		return h, ""
	}
	h.positions = linePositions
	_, inHost := region.(*model.Host)
	switch n := it.(type) {
	case *model.Option:
		h.anchor = "option:" + owner + "/" + optionName(n.Space, n.Name)
		return h, ""
	case *model.FixedAddress:
		if inHost {
			h.anchor = owner + "/fixed-address"
			return h, ""
		}
	case *model.Hardware:
		if inHost {
			h.anchor = owner + "/hardware"
			return h, ""
		}
	}
	h.prefix = "statement:" + owner + "/"
	switch region.(type) {
	case *model.Key, *model.Zone:
		// The keyword alone: a key's statements hold its secret.
		kw := kindName(it)
		if pm, ok := it.(*model.Param); ok {
			kw = pm.Name
		}
		h.anchor = h.prefix + kw
	default:
		h.text = func() (string, error) { return lineText(defs, region, it) }
	}
	return h, ""
}

// lineText is the text of item it of region (the top level, a host, a
// subnet, a pool, a shared network, a group, a class, a subclass, a
// failover peer, or a body of a block): it rendered alone, without comments, in a region of
// the same kind after the option definitions defs, its lines joined by
// one space, without the final ";".
func lineText(defs []model.GlobalItem, region, it any) (string, error) {
	wrap := func(item any) *model.Global {
		g := &model.Global{Body: slices.Clone(defs)}
		switch region.(type) {
		case *model.Global:
			if item != nil {
				g.Body = append(g.Body, item.(model.GlobalItem))
			}
		case *model.Host:
			h := &model.Host{Name: "x"}
			if item != nil {
				h.Body = []model.HostItem{item.(model.HostItem)}
			}
			g.Body = append(g.Body, h)
		case *model.Subnet:
			sn := l2Network
			if item != nil {
				sn.Body = []model.SubnetItem{item.(model.SubnetItem)}
			}
			g.Body = append(g.Body, &sn)
		case *model.Pool:
			sn, pl := l2Network, &model.Pool{}
			if item != nil {
				pl.Body = []model.PoolItem{item.(model.PoolItem)}
			}
			sn.Body = []model.SubnetItem{pl}
			g.Body = append(g.Body, &sn)
		case *model.SharedNetwork:
			sn := &model.SharedNetwork{Name: "x"}
			if item != nil {
				sn.Body = []model.SharedNetworkItem{item.(model.SharedNetworkItem)}
			}
			g.Body = append(g.Body, sn)
		case *model.Group:
			gr := &model.Group{}
			if item != nil {
				gr.Body = []model.GroupItem{item.(model.GroupItem)}
			}
			g.Body = append(g.Body, gr)
		case *model.Class, *model.Subclass:
			// A subclass's line is rendered in a class: a subclass without a
			// body renders in the statement form.
			c := &model.Class{Keyword: "class", Name: "x"}
			if item != nil {
				ci, ok := item.(model.ClassItem)
				if !ok {
					return nil
				}
				c.Body = []model.ClassItem{ci}
			}
			g.Body = append(g.Body, c)
		case *model.FailoverPeer:
			fp := &model.FailoverPeer{Name: "x"}
			if item != nil {
				fp.Body = []model.FailoverPeerItem{item.(model.FailoverPeerItem)}
			}
			g.Body = append(g.Body, fp)
		case *model.If, *model.Elsif, *model.Else, *model.Switch, *model.On, *model.Define:
			// A statement of an executable body: rendered in an if.
			iff := &model.If{Cond: execCond}
			if item != nil {
				x, ok := item.(model.ExecItem)
				if !ok {
					return nil
				}
				iff.Body = []model.ExecItem{x}
			}
			g.Body = append(g.Body, iff)
		default:
			return nil
		}
		return g
	}
	lines := func(g *model.Global) ([]string, error) {
		if g == nil {
			return nil, fmt.Errorf("api: no text for a statement of %T", region)
		}
		out, err := render.Render(&model.Model{Version: model.ModelVersion, Global: g})
		if err != nil {
			return nil, err
		}
		return strings.Split(string(out), "\n"), nil
	}
	full, err := lines(wrap(bareItem(it)))
	if err != nil {
		return "", err
	}
	empty, err := lines(wrap(nil))
	if err != nil {
		return "", err
	}
	k := 0
	for k < len(empty) && k < len(full) && empty[k] == full[k] {
		k++
	}
	j := 0
	for j < len(empty)-k && j < len(full)-k && empty[len(empty)-1-j] == full[len(full)-1-j] {
		j++
	}
	var words []string
	for _, l := range full[k : len(full)-j] {
		if l = strings.TrimSpace(l); l != "" {
			words = append(words, l)
		}
	}
	return strings.TrimSuffix(strings.Join(words, " "), ";"), nil
}

// commentRef is one comment of a model: its holder, its index in the
// holder's Comments (or a free group's Lines), and its resource fields.
type commentRef struct {
	h                          *holder
	i                          int
	id, anchor, position, text string
}

// commentID derives a comment's id from its anchor, position, text and
// ordinal among identical comments at the anchor.
func commentID(key string, ordinal int) string {
	sum := sha256.Sum256([]byte(key + "\x00" + strconv.Itoa(ordinal)))
	return hex.EncodeToString(sum[:8])
}

// commentRefs lists every comment of m in model order.
func commentRefs(m *model.Model) []commentRef {
	var out []commentRef
	ord := map[string]int{}
	add := func(h *holder, i int, pos, text string) {
		a := h.anchorOf()
		key := a + "\x00" + pos + "\x00" + text
		out = append(out, commentRef{h: h, i: i, id: commentID(key, ord[key]), anchor: a, position: pos, text: text})
		ord[key]++
	}
	for _, h := range holdersOf(m) {
		if fc, ok := h.it.(*model.FreeComment); ok {
			for i, l := range fc.Lines {
				add(h, i, posBefore, l)
			}
			continue
		}
		if cs := commentsField(h.it); cs != nil {
			for i, c := range *cs {
				add(h, i, positionOf(c.Kind), c.Text)
			}
		}
	}
	return out
}

// commentView is the comment resource.
func commentView(c commentRef) map[string]any {
	return map[string]any{"id": c.id, "anchor": c.anchor, "position": c.position, "text": c.text,
		"read_only": c.h.positions == nil}
}

// findComment is the comment of m with id, else a 404.
func findComment(m *model.Model, id string) (commentRef, error) {
	for _, c := range commentRefs(m) {
		if c.id == id {
			return c, nil
		}
	}
	return commentRef{}, notFound()
}

// commentResource answers with the comment id names, or the id alone once
// it is gone.
func commentResource(id *string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		if c, err := findComment(m, *id); err == nil {
			return commentView(c), nil
		}
		return map[string]any{"id": *id}, nil
	}
}

func commentRefusal(status int, path, code, msg string) error {
	return &draft.Refusal{Status: status, Errors: validate.Errors{{Path: path, Code: code, Message: msg}}}
}

func readOnlyAnchor() error {
	return commentRefusal(http.StatusUnprocessableEntity, "anchor", "read_only_anchor",
		"comments in this region are read-only: it has no endpoints yet; edit them through import")
}

// resolveAnchor is the holder a write to anchor goes to: 422 when no
// holder has it or it is read-only, 409 when several do.
func resolveAnchor(m *model.Model, anchor string) (*holder, error) {
	var hit []*holder
	for _, h := range holdersOf(m) {
		if _, ok := h.it.(*model.FreeComment); ok {
			continue // "global" is the top level itself
		}
		if h.text != nil && !strings.HasPrefix(anchor, h.prefix) {
			continue // spare rendering statements of other owners
		}
		if h.anchorOf() == anchor {
			hit = append(hit, h)
		}
	}
	switch {
	case len(hit) == 0:
		return nil, commentRefusal(http.StatusUnprocessableEntity, "anchor", "unknown_anchor", "no item of the draft has this anchor")
	case len(hit) > 1:
		return nil, commentRefusal(http.StatusConflict, "anchor", "ambiguous", "several items of the draft have this anchor; edit their comments through import")
	case hit[0].positions == nil:
		return nil, readOnlyAnchor()
	}
	return hit[0], nil
}

// placeable refuses a position the holder does not take.
func placeable(h *holder, pos string) error {
	if !slices.Contains(h.positions, pos) {
		return commentRefusal(http.StatusUnprocessableEntity, "position", "invalid_position",
			"this anchor takes the positions "+strings.Join(h.positions, ", "))
	}
	return nil
}

// addComment adds a comment to h at pos and returns where it is: the
// holder struct and its index. A global comment is a new free group at the
// end of the file.
func addComment(m *model.Model, h *holder, pos, text string) (any, int) {
	if _, ok := h.it.(*model.Global); ok {
		fc := &model.FreeComment{Lines: []string{text}}
		m.Global.Body = append(m.Global.Body, fc)
		return fc, 0
	}
	cs := commentsField(h.it)
	*cs = append(*cs, model.Comment{Text: text, Kind: writePositions[pos]})
	return h.it, len(*cs) - 1
}

// removeComment deletes c from m; an emptied free group goes too.
func removeComment(m *model.Model, c commentRef) {
	fc, ok := c.h.it.(*model.FreeComment)
	if !ok {
		cs := commentsField(c.h.it)
		*cs = slices.Delete(*cs, c.i, c.i+1)
		return
	}
	fc.Lines = slices.Delete(fc.Lines, c.i, c.i+1)
	if len(fc.Lines) == 0 {
		m.Global.Body = slices.DeleteFunc(m.Global.Body, func(it model.GlobalItem) bool { return it == model.GlobalItem(fc) })
	}
}

// commentPlaces lists the comments of m by API anchor and position, for
// the pipeline's comment check (draft.Pipeline.CommentPlaces).
func commentPlaces(m *model.Model) []draft.CommentPlace {
	var out []draft.CommentPlace
	for _, c := range commentRefs(m) {
		out = append(out, draft.CommentPlace{Anchor: c.anchor, Position: c.position, Text: c.text, ID: c.id})
	}
	return out
}

// settle sets *id to the id of the comment now at index i of holder
// struct it. The pipeline's comment check then refuses a placement that
// does not round-trip (the anchor rule).
func settle(m *model.Model, it any, i int, id *string) error {
	for _, c := range commentRefs(m) {
		if c.h.it == it && c.i == i {
			*id = c.id
		}
	}
	return nil
}

// commentRequest is the body of POST /v1/comments and PATCH
// /v1/comments/{id}; id and read_only are read-only.
type commentRequest struct {
	Anchor   *string         `json:"anchor"`
	Position *string         `json:"position"`
	Text     *string         `json:"text"`
	ID       json.RawMessage `json:"id"`
	ReadOnly json.RawMessage `json:"read_only"`
}

// parseComment decodes and checks a comment request: on POST anchor,
// position and text are required. Text is one line starting with "#"
// without control characters; position is one a write may set.
func parseComment(body []byte, post bool) (commentRequest, error) {
	var req commentRequest
	if err := decodeStrict(body, &req); err != nil {
		return req, err
	}
	var errs validate.Errors
	if req.ID != nil {
		errs = append(errs, readOnly("id"))
	}
	if req.ReadOnly != nil {
		errs = append(errs, readOnly("read_only"))
	}
	for _, f := range []struct {
		name string
		v    *string
	}{{"anchor", req.Anchor}, {"position", req.Position}, {"text", req.Text}} {
		if post && f.v == nil {
			errs = append(errs, required(f.name))
		}
	}
	if req.Anchor != nil && *req.Anchor == "" {
		errs = append(errs, invalidValue("anchor", "anchor must not be empty"))
	}
	if req.Position != nil {
		if _, ok := writePositions[*req.Position]; !ok {
			errs = append(errs, invalidValue("position", "position must be one of before, inline, trailing, section"))
		}
	}
	if req.Text != nil {
		t := *req.Text
		if !strings.HasPrefix(t, "#") || !utf8.ValidString(t) || strings.ContainsFunc(t, unicode.IsControl) {
			errs = append(errs, invalidValue("text", `text must be one line starting with "#", without control characters`))
		}
	}
	if len(errs) > 0 {
		return req, errs
	}
	return req, nil
}

// commentPost is the edit of POST /v1/comments; id receives the new
// comment's id.
func commentPost(body []byte, id *string) (func(*model.Model) error, draft.ChangeDesc, error) {
	req, err := parseComment(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	a, pos, text := *req.Anchor, *req.Position, *req.Text
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/comments", Summary: "add " + pos + " comment at " + a}
	return func(m *model.Model) error {
		h, err := resolveAnchor(m, a)
		if err != nil {
			return err
		}
		if err := placeable(h, pos); err != nil {
			return err
		}
		it, i := addComment(m, h, pos, text)
		return settle(m, it, i, id)
	}, desc, nil
}

// editCommentPatch is the edit of PATCH /v1/comments/{id}: the text is
// changed in place; a new anchor or position moves the comment to the end
// of its new group. id receives the comment's id afterwards.
func editCommentPatch(old string, body []byte, id *string) (func(*model.Model) error, draft.ChangeDesc, error) {
	req, err := parseComment(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: commentPath(old), Summary: "edit comment " + old}
	return func(m *model.Model) error {
		c, err := findComment(m, old)
		if err != nil {
			return err
		}
		if c.h.positions == nil {
			return readOnlyAnchor()
		}
		a, pos, text := cmpOrPtr(req.Anchor, c.anchor), cmpOrPtr(req.Position, c.position), cmpOrPtr(req.Text, c.text)
		if a == c.anchor && pos == c.position {
			if fc, ok := c.h.it.(*model.FreeComment); ok {
				fc.Lines[c.i] = text
			} else {
				(*commentsField(c.h.it))[c.i].Text = text
			}
			return settle(m, c.h.it, c.i, id)
		}
		h, err := resolveAnchor(m, a)
		if err != nil {
			return err
		}
		if err := placeable(h, pos); err != nil {
			return err
		}
		removeComment(m, c)
		it, i := addComment(m, h, pos, text)
		return settle(m, it, i, id)
	}, desc, nil
}

// cmpOrPtr is *p, or def when p is nil.
func cmpOrPtr(p *string, def string) string {
	if p == nil {
		return def
	}
	return *p
}

// editCommentDelete is the edit of DELETE /v1/comments/{id}.
func editCommentDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: commentPath(id), Summary: "delete comment " + id}
	return func(m *model.Model) error {
		c, err := findComment(m, id)
		if err != nil {
			return err
		}
		if c.h.positions == nil {
			return readOnlyAnchor()
		}
		removeComment(m, c)
		return nil
	}, desc
}

// handleCommentList answers every comment of the draft (or the base) in
// model order; ?anchor= keeps those at one anchor.
func (s *Server) handleCommentList(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	want, filter := r.URL.Query()["anchor"]
	list := []map[string]any{}
	for _, c := range commentRefs(m) {
		if !filter || slices.Contains(want, c.anchor) {
			list = append(list, commentView(c))
		}
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"comments": list})
}

// handleCommentGet answers one comment by id.
func (s *Server) handleCommentGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	c, err := findComment(m, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, commentView(c))
}
