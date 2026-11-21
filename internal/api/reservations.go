package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterReservations registers the reservation (host) routes.
func (s *Server) RegisterReservations() {
	s.HandleFunc("GET /v1/reservations", s.handleHostList)
	s.HandleFunc("POST /v1/reservations", s.handleHostPost)
	s.HandleFunc("GET /v1/reservations/{host}", s.handleHostGet)
	s.HandleFunc("PATCH /v1/reservations/{host}", s.handleHostPatch)
	s.HandleFunc("DELETE /v1/reservations/{host}", s.handleHostDelete)
	s.HandleFunc("PUT /v1/reservations/{host}/options/{name}", s.handleHostOptionPut)
	s.HandleFunc("DELETE /v1/reservations/{host}/options/{name}", s.handleHostOptionDelete)
	s.HandleFunc("POST /v1/reservations/{host}/statements", s.handleHostStatementPost)
	s.HandleFunc("DELETE /v1/reservations/{host}/statements", s.handleHostStatementDelete)
}

// clientIDOption is the option that holds a host's client identifier.
const clientIDOption = "dhcp-client-identifier"

// hostAt is a host found in a model: the host, the key path of its
// enclosing region (as model.CommentAnchors spells it) and its place in
// that region's Body.
type hostAt struct {
	host   *model.Host
	parent string
	body   reflect.Value
	index  int
}

// findHosts returns every host of m wherever it is declared, in model order.
func findHosts(m *model.Model) []hostAt {
	var out []hostAt
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		f := v.Elem().FieldByName("Body")
		if !f.IsValid() || f.Kind() != reflect.Slice {
			return
		}
		seen := map[string]int{}
		for i := range f.Len() {
			it := f.Index(i).Elem()
			if it.Kind() != reflect.Pointer || it.Elem().Kind() != reflect.Struct {
				continue
			}
			if h, ok := it.Interface().(*model.Host); ok {
				out = append(out, hostAt{h, path, f, i})
				continue
			}
			seg := model.Segment(it.Interface())
			n := seen[seg]
			seen[seg]++
			walk(it, fmt.Sprintf("%s/%s#%d", path, seg, n))
		}
	}
	if m != nil && m.Global != nil {
		walk(reflect.ValueOf(m.Global), "Global")
	}
	return out
}

// findHost returns the host of m named exactly name.
func findHost(m *model.Model, name string) (hostAt, bool) {
	for _, h := range findHosts(m) {
		if h.host.Name == name {
			return h, true
		}
	}
	return hostAt{}, false
}

// remove deletes the host from its region.
func (h hostAt) remove() {
	n := h.body.Len()
	reflect.Copy(h.body.Slice(h.index, n), h.body.Slice(h.index+1, n))
	h.body.Index(n - 1).SetZero()
	h.body.SetLen(n - 1)
}

// isClientID reports whether x is a host's client-identifier option.
func isClientID(x model.HostItem) bool {
	o, ok := x.(*model.Option)
	return ok && optionName(o.Space, o.Name) == clientIDOption
}

// isHostOption is an option other than the client identifier.
func isHostOption(x model.HostItem) bool { return isOption(x) && !isClientID(x) }

func isHardware(x model.HostItem) bool { _, ok := x.(*model.Hardware); return ok }
func isFixed(x model.HostItem) bool    { _, ok := x.(*model.FixedAddress); return ok }

// bare is a copy of a host item without its comments.
func bare(it model.HostItem) model.HostItem { return bareItem(it).(model.HostItem) }

// hostView is the reservation resource of h, read from the masked model mm
// whose option definitions are defs.
func hostView(mm *model.Model, defs []model.GlobalItem, h hostAt) (map[string]any, error) {
	// text renders it, without comments, alone in a host after the option
	// definitions and returns its lines, unindented, without the final ";".
	text := func(it model.HostItem) (string, error) {
		body := append(slices.Clone(defs), &model.Host{Name: "x", Body: []model.HostItem{bare(it)}})
		out, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: body}})
		if err != nil {
			return "", err
		}
		// The host renders as "host x", "{", the item's lines, "}".
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		hdr := len(lines) - 1
		for hdr > 0 && lines[hdr] != "host x" {
			hdr--
		}
		item := lines[min(hdr+2, len(lines)-1) : len(lines)-1]
		for i, l := range item {
			item[i] = strings.TrimPrefix(l, "\t")
		}
		return strings.TrimSuffix(strings.TrimSpace(strings.Join(item, "\n")), ";"), nil
	}
	v := map[string]any{"name": h.host.Name, "mac": "", "client_id": "", "parent": h.parent}
	fixed := []string{}
	opts := []globalOption{}
	stmts := []globalStatement{}
	other := []otherItem{}
	for _, it := range h.host.Body {
		switch n := it.(type) {
		case *model.Hardware:
			if strings.EqualFold(n.MAC.Type, "ethernet") {
				v["mac"] = n.MAC.Addr.Canonical()
			} else {
				v["mac"] = n.MAC.Canonical()
			}
		case *model.FixedAddress:
			for _, a := range n.Addrs {
				fixed = append(fixed, a.Canonical())
			}
		case *model.Option:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			val := strings.TrimSpace(strings.TrimPrefix(line, string(n.Op)+" "+optionName(n.Space, n.Name)))
			if isClientID(n) {
				v["client_id"] = val
				continue
			}
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val})
		case *model.Param, *model.Permit:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			kw := ""
			if p, ok := n.(*model.Param); ok {
				kw = p.Name
			} else {
				kw = n.(*model.Permit).Keyword
			}
			stmts = append(stmts, globalStatement{Keyword: kw, Text: line})
		default:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			other = append(other, otherItem{Kind: kindName(n), Text: line})
		}
	}
	comments := []string{}
	for _, c := range h.host.Comments {
		comments = append(comments, c.Text)
	}
	v["fixed_addresses"], v["options"], v["statements"], v["comments"], v["other"] = fixed, opts, stmts, comments, other
	return v, nil
}

// maskedHosts is the masked copy of m, its option definitions and its hosts.
func maskedHosts(m *model.Model) (*model.Model, []model.GlobalItem, []hostAt, error) {
	mm, err := m.Masked()
	if err != nil {
		return nil, nil, nil, err
	}
	var defs []model.GlobalItem
	for _, it := range mm.Global.Body {
		if isDefinition(it) {
			defs = append(defs, it)
		}
	}
	return mm, defs, findHosts(mm), nil
}

// hostResource is the view of the host of m named name, or {"name": name}
// when there is none (after a delete).
func hostResource(name string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, hosts, err := maskedHosts(m)
		if err != nil {
			return nil, err
		}
		for _, h := range hosts {
			if h.host.Name == name {
				return hostView(mm, defs, h)
			}
		}
		return map[string]any{"name": name}, nil
	}
}

// optString is a JSON string field that tells omitted from null or "".
type optString struct {
	Set   bool
	Value string // "" for null
}

// UnmarshalJSON records that the field was sent.
func (o *optString) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// hostRequest is the body of POST and PATCH /v1/reservations.
type hostRequest struct {
	Name     *string   `json:"name"`
	MAC      optString `json:"mac"`
	ClientID optString `json:"client_id"`
	// FixedAddresses takes IPv4 addresses only, not host names.
	FixedAddresses *[]string          `json:"fixed_addresses"`
	Options        *[]globalOption    `json:"options"`
	Statements     *[]globalStatement `json:"statements"`
	Comments       *[]string          `json:"comments"`
	Parent         json.RawMessage    `json:"parent"`
	Other          json.RawMessage    `json:"other"`
}

// hostFields is a parsed hostRequest. A nil item with its set flag clears
// the field.
type hostFields struct {
	name              string
	hasName           bool
	mac               *model.Hardware
	macSet            bool
	cid               *model.Option
	cidSet            bool
	fixed             *model.FixedAddress
	fixedSet          bool
	opts, stmts       []model.HostItem
	optsSet, stmtsSet bool
	comments          []model.Comment
	commentsSet       bool
}

// parseHost runs L1 and L2 on a reservation body.
func parseHost(body []byte) (hostFields, error) {
	var req hostRequest
	if err := decodeStrict(body, &req); err != nil {
		return hostFields{}, err
	}
	var p hostFields
	var errs validate.Errors
	collect := func(err error) {
		var e validate.Errors
		if errors.As(err, &e) {
			errs = append(errs, e...)
		}
	}
	if req.Parent != nil {
		errs = append(errs, readOnly("parent"))
	}
	if req.Other != nil {
		errs = append(errs, readOnly("other"))
	}
	if req.Name != nil {
		n, e := validate.ParseHostName("name", *req.Name)
		errs = append(errs, e...)
		p.name, p.hasName = string(n), true
	}
	if p.macSet = req.MAC.Set; p.macSet && req.MAC.Value != "" {
		mac, e := validate.ParseMAC("mac", req.MAC.Value)
		errs = append(errs, e...)
		p.mac = &model.Hardware{MAC: mac}
	}
	if p.cidSet = req.ClientID.Set; p.cidSet && req.ClientID.Value != "" {
		v, e := validate.ParseClientID("client_id", req.ClientID.Value)
		errs = append(errs, e...)
		if len(e) == 0 {
			o, err := validate.ParseOption(validate.Host, "option "+clientIDOption+" "+v.Canonical())
			if err != nil {
				collect(atPath(err, "client_id"))
			}
			p.cid = &o
		}
	}
	if req.FixedAddresses != nil {
		p.fixedSet = true
		var addrs []model.Value
		for i, s := range *req.FixedAddresses {
			a, e := validate.ParseIPv4("fixed_addresses["+strconv.Itoa(i)+"]", s)
			errs = append(errs, e...)
			addrs = append(addrs, a)
		}
		if len(addrs) > 0 {
			p.fixed = &model.FixedAddress{Addrs: addrs}
		}
	}
	if req.Options != nil {
		p.optsSet = true
		for i, o := range *req.Options {
			path := "options[" + strconv.Itoa(i) + "]"
			it, err := parseHostOption(path, o.Op, optionName(o.Space, o.Name), o.Value)
			if err != nil {
				collect(err)
				continue
			}
			p.opts = append(p.opts, it)
		}
	}
	if req.Statements != nil {
		p.stmtsSet = true
		for i, st := range *req.Statements {
			it, err := parseHostStatement("statements["+strconv.Itoa(i)+"]", st.Text)
			if err != nil {
				collect(err)
				continue
			}
			p.stmts = append(p.stmts, it)
		}
	}
	if req.Comments != nil {
		p.commentsSet = true
		for i, c := range *req.Comments {
			if !strings.HasPrefix(c, "#") || strings.ContainsAny(c, "\r\n") {
				errs = append(errs, validate.FieldError{Path: "comments[" + strconv.Itoa(i) + "]", Code: "invalid_comment", Message: `must be one line starting with "#"`})
				continue
			}
			p.comments = append(p.comments, model.Comment{Text: c, Kind: model.Before})
		}
	}
	if len(errs) > 0 {
		return p, errs
	}
	if dups := repeated(p.opts, "options"); len(dups) > 0 {
		return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
	}
	if dups := repeated(p.stmts, "statements"); len(dups) > 0 {
		return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
	}
	return p, nil
}

// parseHostOption builds a host option through L2; the client identifier is
// refused, as it is the client_id field.
func parseHostOption(path, op, name, value string) (*model.Option, error) {
	o, err := parseOptionIn(validate.Host, path, op, name, value)
	if err != nil {
		return nil, err
	}
	if isClientID(o) {
		return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: "the client identifier is managed through the client_id field"}}
	}
	return o, nil
}

// parseHostStatement builds a Param or Permit of a host from statement text
// through L2. Any other kind is refused with a message naming where it
// belongs.
func parseHostStatement(path, text string) (model.HostItem, error) {
	it, err := validate.ParseStatement(validate.Host, text)
	if err != nil {
		return nil, atPath(err, path)
	}
	var msg string
	switch n := it.(type) {
	case *model.Param:
		if errs := validate.RefuseMasked(path, n); len(errs) > 0 {
			return nil, errs
		}
		return n, nil
	case *model.Permit:
		return n, nil
	case *model.Option:
		msg = "options are managed through PUT /v1/reservations/{host}/options/{name}"
	case *model.Hardware:
		msg = "the hardware address is managed through the mac field"
	case *model.FixedAddress:
		msg = "fixed addresses are managed through the fixed_addresses field"
	default:
		msg = "this statement is not managed through /v1/reservations/{host}/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// several is the 409 for a field held by more than one item of the host.
func several(field string) error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: field, Code: "ambiguous", Message: "the host has several items for this field; the request is ambiguous"}}}
}

// setOne replaces the one item of body for which match is true by it (with
// the old item's comments), inserts it with ins when there is none, or
// deletes the match when it is nil. Several matches are a 409 for field.
func setOne(body []model.HostItem, match func(model.HostItem) bool, it model.HostItem, ins func([]model.HostItem, model.HostItem) []model.HostItem, field string) ([]model.HostItem, error) {
	var at []int
	for i, x := range body {
		if match(x) {
			at = append(at, i)
		}
	}
	switch {
	case len(at) > 1:
		return body, several(field)
	case it == nil && len(at) == 1:
		return slices.Delete(body, at[0], at[0]+1), nil
	case it == nil:
		return body, nil
	case len(at) == 1:
		setHostComments(it, commentsOfHost(body[at[0]]))
		body[at[0]] = it
		return body, nil
	}
	return ins(body, it), nil
}

func commentsOfHost(it model.HostItem) []model.Comment {
	switch n := it.(type) {
	case *model.Hardware:
		return slices.Clone(n.Comments)
	case *model.FixedAddress:
		return slices.Clone(n.Comments)
	}
	return slices.Clone(commentsOf(it))
}

func setHostComments(it model.HostItem, c []model.Comment) {
	switch n := it.(type) {
	case *model.Hardware:
		n.Comments = c
	case *model.FixedAddress:
		n.Comments = c
	default:
		setComments(it, c)
	}
}

// atEndAfter is the inserter that places an item after the last item for
// which same is true, else at the end.
func atEndAfter(same func(model.HostItem) bool) func([]model.HostItem, model.HostItem) []model.HostItem {
	return func(b []model.HostItem, it model.HostItem) []model.HostItem {
		return insertAfter(b, it, same, nil, true)
	}
}

// apply edits h in place with the fields p sets.
func (p hostFields) apply(h *model.Host) error {
	var err error
	if p.fixedSet {
		var fixed model.HostItem
		if p.fixed != nil {
			fixed = p.fixed
		}
		if h.Body, err = setOne(h.Body, isFixed, fixed, func(b []model.HostItem, it model.HostItem) []model.HostItem { return slices.Insert(b, 0, it) }, "fixed_addresses"); err != nil {
			return err
		}
	}
	if p.macSet {
		var hw model.HostItem
		if p.mac != nil {
			hw = p.mac
		}
		if h.Body, err = setOne(h.Body, isHardware, hw, func(b []model.HostItem, it model.HostItem) []model.HostItem {
			return insertAfter(b, it, isFixed, nil, false)
		}, "mac"); err != nil {
			return err
		}
	}
	if p.cidSet {
		var cid model.HostItem
		if p.cid != nil {
			cid = p.cid
		}
		if h.Body, err = setOne(h.Body, isClientID, cid, atEndAfter(isOption[model.HostItem]), "client_id"); err != nil {
			return err
		}
	}
	if p.optsSet {
		h.Body = replaceItems(h.Body, isHostOption, p.opts, atEndAfter(isHostOption))
	}
	if p.stmtsSet {
		h.Body = replaceItems(h.Body, isStatement[model.HostItem], p.stmts, atEndAfter(isStatement[model.HostItem]))
	}
	if p.commentsSet {
		h.Comments = p.comments
	}
	return nil
}

// placeHost inserts h at the top level after the host with the nearest
// lower fixed address, else after the last host, else at the end. The new
// host is placed by its first IPv4 fixed address; every address of a
// neighbour counts.
func placeHost(g *model.Global, h *model.Host) {
	var addr netip.Addr
	for _, it := range h.Body {
		if fa, ok := it.(*model.FixedAddress); ok {
			for _, a := range fa.Addrs {
				if ad, ok := a.(model.Addr); ok && !addr.IsValid() {
					addr = ad.IP
				}
			}
		}
	}
	best, last := -1, -1
	var bestAddr netip.Addr
	for i, it := range g.Body {
		x, ok := it.(*model.Host)
		if !ok {
			continue
		}
		last = i
		if !addr.IsValid() {
			continue
		}
		for _, y := range x.Body {
			fa, ok := y.(*model.FixedAddress)
			if !ok {
				continue
			}
			for _, a := range fa.Addrs {
				if ad, ok := a.(model.Addr); ok && ad.IP.Less(addr) && (best < 0 || !ad.IP.Less(bestAddr)) {
					best, bestAddr = i, ad.IP
				}
			}
		}
	}
	at := best
	if at < 0 {
		at = last
	}
	if at < 0 {
		at = len(g.Body) - 1
	}
	g.Body = slices.Insert(g.Body, at+1, model.GlobalItem(h))
}

// hostExists is the 409 for a host name already declared.
func hostExists() error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "name", Code: "exists", Message: "a host with this name is already declared"}}}
}

func hostPath(name string) string { return "/v1/reservations/" + name }

// hostPost is the edit of POST /v1/reservations, with the new host's name:
// a new host placed by placeHost; a duplicate exact name is a 409.
func hostPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseHost(body)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	if !p.hasName {
		return nil, draft.ChangeDesc{}, "", validate.Errors{{Path: "name", Code: "required", Message: "name is required"}}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/reservations", Summary: "add reservation " + p.name}
	return func(m *model.Model) error {
		if _, ok := findHost(m, p.name); ok {
			return hostExists()
		}
		h := &model.Host{Name: p.name}
		if err := p.apply(h); err != nil {
			return err
		}
		if err := oneHardware(h); err != nil {
			return err
		}
		placeHost(m.Global, h)
		return nil
	}, desc, p.name, nil
}

// oneHardware refuses a host with more than one hardware statement.
func oneHardware(h *model.Host) error {
	n := 0
	for _, it := range h.Body {
		if isHardware(it) {
			n++
		}
	}
	if n > 1 {
		return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "mac", Code: "several_hardware", Message: "the host has more than one hardware statement, which the API does not manage"}}}
	}
	return nil
}

// editHostPatch is the edit of PATCH /v1/reservations/{host}: the fields
// sent are changed in place wherever the host is declared; a name change is
// a rename passed to L3.
func editHostPatch(name string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseHost(body)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: hostPath(name), Summary: "edit reservation " + name}
	rename := p.hasName && p.name != name
	if rename {
		desc.Renames = map[string]string{name: p.name}
		desc.Summary = "rename reservation " + name + " to " + p.name
	}
	return func(m *model.Model) error {
		h, ok := findHost(m, name)
		if !ok {
			return notFound()
		}
		if rename {
			if _, ok := findHost(m, p.name); ok {
				return hostExists()
			}
			h.host.Name = p.name
		}
		if err := p.apply(h.host); err != nil {
			return err
		}
		return oneHardware(h.host)
	}, desc, nil
}

// editHostDelete is the edit of DELETE /v1/reservations/{host}.
func editHostDelete(name string) (func(*model.Model) error, draft.ChangeDesc, error) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: hostPath(name), Summary: "delete reservation " + name}
	return func(m *model.Model) error {
		h, ok := findHost(m, name)
		if !ok {
			return notFound()
		}
		h.remove()
		return nil
	}, desc, nil
}

// onHost is an edit of the body of the host named name; 404 when absent.
func onHost(name string, f func([]model.HostItem) ([]model.HostItem, error)) func(*model.Model) error {
	return func(m *model.Model) (err error) {
		h, ok := findHost(m, name)
		if !ok {
			return notFound()
		}
		if h.host.Body, err = f(h.host.Body); err != nil {
			return err
		}
		return oneHardware(h.host)
	}
}

// editHostOptionPut is the edit of PUT /v1/reservations/{host}/options/{name}:
// replace the option in place, or add it after the host's last option.
// Several items with the name are refused as ambiguous.
func editHostOptionPut(host, name string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	var req struct {
		Value string `json:"value"`
		Op    string `json:"op"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	if req.Op == "" {
		req.Op = "option"
	}
	o, err := parseHostOption("", req.Op, name, req.Value)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPut, Path: hostPath(host) + "/options/" + name, Summary: "set option " + name + " of reservation " + host}
	return onHost(host, func(b []model.HostItem) ([]model.HostItem, error) {
		return putOption(b, name, o, atEndAfter(isHostOption))
	}), desc, nil
}

// editHostOptionDelete is the edit of DELETE
// /v1/reservations/{host}/options/{name}: 404 when absent, 409 when several
// items have the name.
func editHostOptionDelete(host, name string) (func(*model.Model) error, draft.ChangeDesc, error) {
	name = strings.TrimPrefix(name, "dhcp.")
	if name == clientIDOption {
		return nil, draft.ChangeDesc{}, validate.Errors{{Code: validate.CodeWrongKind, Message: "the client identifier is managed through the client_id field"}}
	}
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: hostPath(host) + "/options/" + name, Summary: "delete option " + name + " of reservation " + host}
	return onHost(host, func(b []model.HostItem) ([]model.HostItem, error) {
		return deleteOption(b, name)
	}), desc, nil
}

// editHostStatementPost is the edit of POST
// /v1/reservations/{host}/statements: add the statement after the host's
// last statement, or replace the named one in place.
func editHostStatementPost(host string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req struct {
		Statement string `json:"statement"`
		Replace   string `json:"replace"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	st, err := parseHostStatement("statement", req.Statement)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	var old any
	if req.Replace != "" {
		if old, err = parseHostStatement("replace", req.Replace); err != nil {
			return nil, draft.ChangeDesc{}, err
		}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: hostPath(host) + "/statements", Summary: "set statement " + itemKey(st)[2:] + " of reservation " + host}
	return onHost(host, func(b []model.HostItem) ([]model.HostItem, error) {
		return postStatement(b, st, old, atEndAfter(isStatement[model.HostItem]))
	}), desc, nil
}

// editHostStatementDelete is the edit of DELETE
// /v1/reservations/{host}/statements.
func editHostStatementDelete(host string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	var req struct {
		Statement string `json:"statement"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	st, err := parseHostStatement("statement", req.Statement)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: hostPath(host) + "/statements", Summary: "delete statement " + itemKey(st)[2:] + " of reservation " + host}
	return onHost(host, func(b []model.HostItem) ([]model.HostItem, error) {
		return deleteStatement(b, st)
	}), desc, nil
}

// readModel is the model a read answers from (?view=deployed for the base)
// and its ETag.
func (s *Server) readModel(w http.ResponseWriter, r *http.Request) (*model.Model, string, bool) {
	id, _, err := s.readID(r)
	if err != nil {
		s.failStore(w, r, err)
		return nil, "", false
	}
	m, _, err := s.pipeline.Revision(r.Context(), id)
	if err != nil {
		s.failStore(w, r, err)
		return nil, "", false
	}
	return m, etag(id), true
}

func (s *Server) handleHostList(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, hosts, err := maskedHosts(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, h := range hosts {
		v, err := hostView(mm, defs, h)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		list = append(list, v)
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"reservations": list})
}

func (s *Server) handleHostGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	name := r.PathValue("host")
	mm, defs, hosts, err := maskedHosts(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	for _, h := range hosts {
		if h.host.Name == name {
			v, err := hostView(mm, defs, h)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			w.Header().Set("ETag", tag)
			writeJSON(w, http.StatusOK, v)
			return
		}
	}
	s.fail(w, r, notFound())
}

func (s *Server) handleHostPost(w http.ResponseWriter, r *http.Request) {
	var name string
	s.applyAs(w, r, func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		edit, desc, n, err := hostPost(b)
		name = n
		return edit, desc, err
	}, func(m *model.Model) (map[string]any, error) { return hostResource(name)(m) },
		http.StatusCreated, func() string { return hostPath(url.PathEscape(name)) })
}

func (s *Server) handleHostPatch(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("host")
	view := name
	s.applyView(w, r, func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		edit, desc, err := editHostPatch(name, b)
		if n, ok := desc.Renames[name]; ok {
			view = n
		}
		return edit, desc, err
	}, func(m *model.Model) (map[string]any, error) { return hostResource(view)(m) })
}

func (s *Server) handleHostDelete(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("host")
	s.applyView(w, r, func([]byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editHostDelete(name)
	}, hostResource(name))
}

func (s *Server) handleHostOptionPut(w http.ResponseWriter, r *http.Request) {
	host, name := r.PathValue("host"), r.PathValue("name")
	s.applyView(w, r, func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editHostOptionPut(host, name, b)
	}, hostResource(host))
}

func (s *Server) handleHostOptionDelete(w http.ResponseWriter, r *http.Request) {
	host, name := r.PathValue("host"), r.PathValue("name")
	s.applyView(w, r, func([]byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editHostOptionDelete(host, name)
	}, hostResource(host))
}

func (s *Server) handleHostStatementPost(w http.ResponseWriter, r *http.Request) {
	host := r.PathValue("host")
	s.applyView(w, r, func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editHostStatementPost(host, b)
	}, hostResource(host))
}

func (s *Server) handleHostStatementDelete(w http.ResponseWriter, r *http.Request) {
	host := r.PathValue("host")
	s.applyView(w, r, func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
		return editHostStatementDelete(host, b)
	}, hostResource(host))
}
