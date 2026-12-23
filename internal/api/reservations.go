package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/expr"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterReservations registers the reservation (host) routes.
func (s *Server) RegisterReservations() {
	s.HandleFunc("GET /v1/reservations", s.handleHostList)
	s.HandleFunc("GET /v1/reservations/{id}", s.handleHostGet)
	s.registerWrites("/v1/reservations")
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

// walkRegions calls visit for each item of m's regions, depth first in
// model order, with the key path of its enclosing region (as
// model.CommentAnchors spells it), that region's Body and its index there.
// It descends into an item that has a Body, and into a conditional's
// elsif and else branches, unless visit returns false.
func walkRegions(m *model.Model, visit func(it any, parent string, body reflect.Value, i int) bool) {
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		if f := v.Elem().FieldByName("Body"); f.IsValid() && f.Kind() == reflect.Slice {
			seen := map[string]int{}
			for i := range f.Len() {
				it := f.Index(i).Elem()
				if it.Kind() != reflect.Pointer || it.Elem().Kind() != reflect.Struct {
					continue
				}
				seg := model.Segment(it.Interface())
				n := seen[seg]
				seen[seg]++
				if visit(it.Interface(), path, f, i) {
					walk(it, fmt.Sprintf("%s/%s#%d", path, seg, n))
				}
			}
		}
		if f := v.Elem().FieldByName("Elsifs"); f.IsValid() && f.Kind() == reflect.Slice {
			for i := range f.Len() {
				walk(f.Index(i), fmt.Sprintf("%s/Elsif#%d", path, i))
			}
		}
		if f := v.Elem().FieldByName("Else"); f.IsValid() && f.Kind() == reflect.Pointer && !f.IsNil() {
			walk(f, path+"/Else")
		}
	}
	if m != nil && m.Global != nil {
		walk(reflect.ValueOf(m.Global), "Global")
	}
}

// findHosts returns every host of m wherever it is declared, in model order.
func findHosts(m *model.Model) []hostAt {
	var out []hostAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		h, ok := it.(*model.Host)
		if ok {
			out = append(out, hostAt{h, parent, body, i})
		}
		return !ok
	})
	return out
}

// findHostByID returns the host of m with the given id: entityByID's
// refusals, then the host's place in m.
func findHostByID(m *model.Model, id string) (hostAt, error) {
	it, err := entityByID(m, id, model.KindHost)
	if err != nil {
		return hostAt{}, err
	}
	for _, h := range findHosts(m) {
		if h.host == it {
			return h, nil
		}
	}
	return hostAt{}, notFound()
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
func (h hostAt) remove() { removeAt(h.body, h.index) }

// removeAt deletes item i of the region Body body.
func removeAt(body reflect.Value, i int) {
	n := body.Len()
	reflect.Copy(body.Slice(i, n), body.Slice(i+1, n))
	body.Index(n - 1).SetZero()
	body.SetLen(n - 1)
}

// isClientID reports whether x is a host's client-identifier option.
func isClientID(x model.HostItem) bool {
	o, ok := x.(*model.Option)
	return ok && optionName(o.Space, o.Name) == clientIDOption
}

// isHostOption is an option other than the client identifier.
func isHostOption(x model.HostItem) bool { return isOption(x) && !isClientID(x) }

// ddnsHostnameParam is the keyword of the host's DNS name statement.
const ddnsHostnameParam = "ddns-hostname"

// CodeInvalidDDNSHostname is the 422 for an empty ddns_hostname.
const CodeInvalidDDNSHostname = "invalid_ddns_hostname"

// CodeSetByExpression is the 422 for a ddns_hostname set on a host whose ddns-hostname is an expression.
const CodeSetByExpression = "set_by_expression"

// isDDNSHostname is any ddns-hostname statement of a host.
func isDDNSHostname(x model.HostItem) bool {
	p, ok := x.(*model.Param)
	return ok && p.Name == ddnsHostnameParam
}

// isTextDDNSHostname is a ddns-hostname with one text value: the
// ddns_hostname field. An expression-valued one stays a statement.
func isTextDDNSHostname(x model.HostItem) bool {
	p, ok := x.(*model.Param)
	if !ok || p.Name != ddnsHostnameParam || p.Expr != nil || len(p.Args) != 1 {
		return false
	}
	_, ok = p.Args[0].(model.Text)
	return ok
}

// isHostStatement is a statement shown in the view's statements.
func isHostStatement(x model.HostItem) bool { return isStatement(x) && !isTextDDNSHostname(x) }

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
	v := map[string]any{"id": h.host.ID, "name": h.host.Name, "mac": "", "hardware": nil, "client_id": "", "parent": model.ParentLabel(model.ParentOf(mm, h.host)), "subnet": nil, "subnet_label": nil}
	if sn, ok := semantic.HostSubnet(mm, h.host); ok {
		v["subnet"] = sn.ID
		v["subnet_label"] = model.SubnetKey(sn)
	}
	v["ddns_hostname"] = nil
	fixed := []string{}
	opts := []globalOption{}
	stmts := []globalStatement{}
	other := []otherItem{}
	for _, it := range h.host.Body {
		switch n := it.(type) {
		case *model.Hardware:
			v["hardware"] = hardwareBody{Type: strings.ToLower(n.MAC.Type), Address: n.MAC.Addr.Canonical()}
			if strings.EqualFold(n.MAC.Type, "ethernet") {
				v["mac"] = n.MAC.Addr.Canonical()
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
				if len(n.Values) == 1 {
					if t, ok := n.Values[0].(model.Text); ok && len(t) > 1 && t[0] == 0 && validate.IsPlainName(string(t[1:])) {
						v["client_id"] = string(t[1:])
					}
				}
				continue
			}
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val, Items: optionItems(mm, n), Expression: n.Expr != nil})
		case *model.Param, *model.Permit:
			if isTextDDNSHostname(n) {
				v["ddns_hostname"] = string(n.(*model.Param).Args[0].(model.Text))
				continue
			}
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			kw := ""
			if p, ok := n.(*model.Param); ok {
				kw = p.Name
				if p.Expr != nil && p.Name == ddnsHostnameParam {
					e, err := expr.Format(p.Expr, expr.Data)
					if err != nil {
						return nil, err
					}
					v["ddns_hostname"] = map[string]any{"expression": e}
				}
			} else {
				kw = n.(*model.Permit).Keyword
			}
			stmts = append(stmts, newStatement(kw, line))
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

// hostResource is the view of the host of m with the given id, or {"id": id}
// when there is none (after a delete).
func hostResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, hosts, err := maskedHosts(m)
		if err != nil {
			return nil, err
		}
		for _, h := range hosts {
			if h.host.ID == id {
				return hostView(mm, defs, h)
			}
		}
		return map[string]any{"id": id}, nil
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

// ddnsField is the ddns_hostname request field: omitted, null, a string, or
// an object (the read form, refused).
type ddnsField struct {
	Set, Null, Obj bool
	Value          string
}

// UnmarshalJSON records what was sent.
func (o *ddnsField) UnmarshalJSON(b []byte) error {
	o.Set = true
	switch {
	case string(b) == "null":
		o.Null = true
		return nil
	case len(b) > 0 && b[0] == '{':
		o.Obj = true
		return nil
	}
	return json.Unmarshal(b, &o.Value)
}

// hardwareBody is the JSON form of a hardware statement.
type hardwareBody struct {
	Type    string `json:"type"`
	Address string `json:"address"`
}

// optHardware is the hardware field, telling omitted from null.
type optHardware struct {
	Set   bool
	Value *hardwareBody // nil for null
}

// UnmarshalJSON records that the field was sent.
func (o *optHardware) UnmarshalJSON(b []byte) error {
	o.Set = true
	if string(b) == "null" {
		return nil
	}
	return decodeStrict(b, &o.Value)
}

// hostRequest is the body of POST and PATCH /v1/reservations.
type hostRequest struct {
	ID   json.RawMessage `json:"id"`
	Name *string         `json:"name"`
	MAC  optString       `json:"mac"`
	// Hardware is the hardware statement of any type; MAC is its ethernet
	// shortcut and the two cannot be sent together.
	Hardware optHardware `json:"hardware"`
	ClientID optString   `json:"client_id"`
	// DDNSHostname is the ddns-hostname text; null means the name.
	DDNSHostname ddnsField `json:"ddns_hostname"`
	// FixedAddresses takes IPv4 addresses only, not host names.
	FixedAddresses *[]string          `json:"fixed_addresses"`
	Options        *[]globalOption    `json:"options"`
	Statements     *[]globalStatement `json:"statements"`
	Comments       *[]string          `json:"comments"`
	// Parent moves the host: "global" or "group:ID-OR-NAME" (parents.go).
	Parent json.RawMessage `json:"parent"`
	Other  json.RawMessage `json:"other"`
	// Subnet is read-only: dhcpd places the host by its fixed address.
	Subnet      json.RawMessage `json:"subnet"`
	SubnetLabel json.RawMessage `json:"subnet_label"`
}

// hostFields is a parsed hostRequest. A nil item with its set flag clears
// the field.
type hostFields struct {
	id                string // POST: the new host's id
	name              string
	hasName           bool
	mac               *model.Hardware
	macSet            bool
	cid               *model.Option
	cidSet            bool
	ddnsSet           bool   // set the ddns-hostname text to ddns
	ddns              string // "" for the host's name
	ddnsImplicit      bool   // POST default: skipped when an expression sets it
	fixed             *model.FixedAddress
	fixedSet          bool
	opts, stmts       []model.HostItem
	optsSet, stmtsSet bool
	late              lateOptions // options parsed when the edit runs
	comments          []model.Comment
	commentsSet       bool
	parent            *parentRef // the region to declare the host in
}

// parseHost runs L1 and L2 on a reservation body.
// A POST's id is parsed by createID, a PATCH's is read-only.
func parseHost(body []byte, post bool) (hostFields, error) {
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
	var perr, ddnsErrs validate.Errors // ddnsErrs are 422 (R-e)
	p.parent, perr = parseParent(req.Parent)
	errs = append(errs, perr...)
	if post {
		id, err := createID(req.ID, model.KindHost)
		if err != nil {
			return hostFields{}, err
		}
		p.id = id
	} else if req.ID != nil {
		errs = append(errs, readOnly("id"))
	}
	if req.Other != nil {
		errs = append(errs, readOnly("other"))
	}
	if req.Name != nil {
		n, e := validate.ParseHostName("name", *req.Name)
		errs = append(errs, e...)
		p.name, p.hasName = string(n), true
	}
	if req.MAC.Set && req.Hardware.Set {
		errs = append(errs, validate.Errors{{Path: "hardware", Code: "mac_and_hardware", Message: "send either mac or hardware, not both"}}...)
	}
	if req.Hardware.Set {
		p.macSet = true
		if hb := req.Hardware.Value; hb != nil {
			mac, e := validate.ParseHardware("hardware", hb.Type, hb.Address)
			errs = append(errs, e...)
			p.mac = &model.Hardware{MAC: mac}
		}
	} else if p.macSet = req.MAC.Set; p.macSet && req.MAC.Value != "" {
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
			} else if m := validate.RefuseMasked("client_id", &o); len(m) > 0 {
				errs = append(errs, m...)
			}
			p.cid = &o
		}
	}
	if d := req.DDNSHostname; d.Set {
		switch {
		case d.Obj:
			errs = append(errs, readOnly("ddns_hostname"))
		case d.Null:
			p.ddnsSet = true
		case d.Value == "":
			ddnsErrs = append(ddnsErrs, validate.FieldError{Path: "ddns_hostname", Code: CodeInvalidDDNSHostname, Message: "ddns_hostname cannot be empty; send null to use the name"})
		default:
			n, e := validate.ParseHostName("ddns_hostname", d.Value)
			errs = append(errs, e...)
			p.ddnsSet, p.ddns = true, string(n)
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
			src, err := optionSource("options["+strconv.Itoa(i)+"]", o.Value, o.Items)
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseHostOption(path, o.Op, optionName(o.Space, o.Name), src, &p.late)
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
			src, err := st.source("statements[" + strconv.Itoa(i) + "]")
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseHostStatement("statements["+strconv.Itoa(i)+"]", src)
			if err != nil {
				collect(err)
				continue
			}
			p.stmts = append(p.stmts, it)
		}
	}
	if req.Comments != nil {
		// Ruling R17: comments are edited through /v1/comments only.
		errs = append(errs, commentsReadOnly())
	}
	if req.Subnet != nil {
		errs = append(errs, readOnly("subnet"))
	}
	if req.SubnetLabel != nil {
		errs = append(errs, readOnly("subnet_label"))
	}
	if len(errs) > 0 {
		return p, errs
	}
	if len(ddnsErrs) > 0 {
		return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: ddnsErrs}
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
func parseHostOption(path, op, name, value string, late *lateOptions) (*model.Option, error) {
	o, err := parseOptionIn(validate.Host, path, op, name, value, late)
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
		if isTextDDNSHostname(n) {
			return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: "ddns-hostname is the ddns_hostname field"}}
		}
		if errs := validate.RefuseMasked(path, n); len(errs) > 0 {
			return nil, errs
		}
		return n, nil
	case *model.Permit:
		return n, nil
	case *model.Option:
		msg = "options are managed through PUT /v1/reservations/{id}/options/{name}"
	case *model.Hardware:
		msg = "the hardware address is managed through the mac and hardware fields"
	case *model.FixedAddress:
		msg = "fixed addresses are managed through the fixed_addresses field"
	default:
		msg = "this statement is not managed through /v1/reservations/{id}/statements"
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
		// An expression ddns-hostname replaces the text one.
		if slices.ContainsFunc(p.stmts, isDDNSHostname) {
			h.Body = slices.DeleteFunc(h.Body, isTextDDNSHostname)
		}
		h.Body = replaceItems(h.Body, isHostStatement, p.stmts, atEndAfter(isHostStatement))
	}
	if p.ddnsSet {
		if err := p.applyDDNS(h); err != nil {
			return err
		}
	}
	if p.commentsSet {
		h.Comments = p.comments
	}
	return nil
}

// applyDDNS sets the text ddns-hostname of h, after the statements of the
// request: an expression-valued one is edited as a statement only (422),
// except for the implicit default of a POST, which yields to it.
func (p hostFields) applyDDNS(h *model.Host) error {
	for _, x := range h.Body {
		if isDDNSHostname(x) && !isTextDDNSHostname(x) {
			if p.ddnsImplicit {
				return nil
			}
			return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "ddns_hostname", Code: CodeSetByExpression, Message: "set by expression; edit the statement"}}}
		}
	}
	val := p.ddns
	if val == "" {
		val = h.Name
	}
	it := &model.Param{Name: ddnsHostnameParam, Args: []model.Value{model.Text(val)}}
	var err error
	h.Body, err = setOne(h.Body, isDDNSHostname, it, atEndAfter(isStatement[model.HostItem]), "ddns_hostname")
	return err
}

// followRename moves the text ddns-hostname of h along with a rename of the
// host from old to its current name, when it equals old ignoring case (DNS
// names have no case).
func followRename(h *model.Host, old string) {
	for _, x := range h.Body {
		if p, ok := x.(*model.Param); ok && isTextDDNSHostname(x) && strings.EqualFold(string(p.Args[0].(model.Text)), old) {
			p.Args = []model.Value{model.Text(h.Name)}
		}
	}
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

func hostPath(id string) string { return "/v1/reservations/" + id }

// hostPost is the edit of POST /v1/reservations, with the new host's id (the
// one sent, else a new one): a new host placed by placeHost, or in its
// parent when one is sent; an id an entity already has is a 409 id_taken, a
// duplicate exact name a 409 exists.
func hostPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseHost(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	if !p.hasName {
		return nil, draft.ChangeDesc{}, "", validate.Errors{{Path: "name", Code: "required", Message: "name is required"}}
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/reservations", Summary: "add reservation " + p.name}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		if _, ok := findHost(m, p.name); ok {
			return hostExists()
		}
		h := &model.Host{Name: p.name, ID: p.id}
		if !p.ddnsSet || p.ddns == "" {
			p.ddnsSet, p.ddnsImplicit = true, true
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		if err := p.apply(h); err != nil {
			return err
		}
		if err := oneHardware(h); err != nil {
			return err
		}
		r, err := parentRegion(m, p.parent, h)
		if err != nil {
			return err
		}
		return placeIn(r, h)
	}, desc, p.id, nil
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

// editHostPatch is the edit of PATCH /v1/reservations/{id}: the fields
// sent are changed in place wherever the host is declared; a name change is
// a plain field change (the pipeline finds the rename by id); a parent moves
// the host, keeping its identity. The summary names the host by id.
func editHostPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseHost(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: hostPath(id), Summary: "edit reservation " + id}
	if p.hasName {
		desc.Summary = "rename reservation " + id + " to " + p.name
	}
	if p.parent != nil {
		desc.Summary += "; move to " + p.parent.String()
	}
	return func(m *model.Model) error {
		h, err := findHostByID(m, id)
		if err != nil {
			return err
		}
		if p.hasName && p.name != h.host.Name {
			if _, ok := findHost(m, p.name); ok {
				return hostExists()
			}
			old := h.host.Name
			h.host.Name = p.name
			followRename(h.host, old)
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		if err := p.apply(h.host); err != nil {
			return err
		}
		if err := oneHardware(h.host); err != nil {
			return err
		}
		if p.parent != nil {
			return moveTo(m, h.host, h.body, h.index, *p.parent)
		}
		return nil
	}, desc, nil
}

// editHostDelete is the edit of DELETE /v1/reservations/{id}.
func editHostDelete(id string) (func(*model.Model) error, draft.ChangeDesc, error) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: hostPath(id), Summary: "delete reservation " + id}
	return func(m *model.Model) error {
		h, err := findHostByID(m, id)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, h.host); err != nil {
			return err
		}
		h.remove()
		return nil
	}, desc, nil
}

// onHost is the locator of hostScope: it runs f on the body of the host
// with the given id (400 or 404 as entityByID) and then refuses several
// hardware statements.
func onHost(id string) func(*model.Model, func([]model.HostItem) ([]model.HostItem, error)) error {
	return func(m *model.Model, f func([]model.HostItem) ([]model.HostItem, error)) (err error) {
		h, err := findHostByID(m, id)
		if err != nil {
			return err
		}
		if h.host.Body, err = f(h.host.Body); err != nil {
			return err
		}
		return oneHardware(h.host)
	}
}

// editHostOptionPut is the edit of PUT /v1/reservations/{id}/options/{name}:
// replace the option in place, or add it after the host's last option.
// Several items with the name are refused as ambiguous.
func editHostOptionPut(host, name string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	return hostScope(host).optionPut(name, body, "")
}

// editHostOptionDelete is the edit of DELETE
// /v1/reservations/{id}/options/{name}: 404 when absent, 409 when several
// items have the name.
func editHostOptionDelete(host, name string) (func(*model.Model) error, draft.ChangeDesc, error) {
	if strings.TrimPrefix(name, "dhcp.") == clientIDOption {
		return nil, draft.ChangeDesc{}, validate.Errors{{Code: validate.CodeWrongKind, Message: "the client identifier is managed through the client_id field"}}
	}
	return hostScope(host).optionDelete(name)
}

// editHostStatementPost is the edit of POST
// /v1/reservations/{id}/statements: add the statement after the host's
// last statement, or replace the named one in place.
func editHostStatementPost(host string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	return hostScope(host).statementPost(body)
}

// editHostStatementDelete is the edit of DELETE
// /v1/reservations/{id}/statements.
func editHostStatementDelete(host string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	return hostScope(host).statementDelete(body)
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
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	subnet := r.URL.Query().Get("subnet")
	if subnet != "" {
		if err := checkID("subnet", subnet, model.KindSubnet); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	origin, lifecycleQ := r.URL.Query().Get("origin"), r.URL.Query().Get("lifecycle")
	if origin != "" && origin != "hand" && origin != "mooring" {
		s.fail(w, r, badRequest("origin", "invalid_value", "origin must be hand or mooring"))
		return
	}
	if lifecycleQ != "" && !slices.Contains(lifecycleStates, lifecycleQ) {
		s.fail(w, r, badRequest("lifecycle", "invalid_state", "lifecycle must be active, stale, not_tracked or never_seen"))
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	var states map[string]string // host id -> lifecycle state, only when filtering by it
	if lifecycleQ != "" {
		states = map[string]string{}
		if s.store != nil {
			rows, _, _, err := s.lifecycleViews(r)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			for _, row := range rows {
				states[row.Host.ID] = row.Status.State
			}
		}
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
	list = filterByName(r, list, "name")
	ids := make([]string, 0, len(list))
	for _, v := range list {
		ids = append(ids, strOf(v["id"]))
	}
	lcs := s.lastChanges(r.Context(), ids)
	for _, v := range list {
		if lc, ok := lcs[strOf(v["id"])]; ok {
			v["last_change"] = lc
		} else {
			v["last_change"] = nil
		}
	}
	q := r.URL.Query().Get("q")
	list = slices.DeleteFunc(list, func(v map[string]any) bool {
		if origin != "" {
			hand := false
			if lc, ok := v["last_change"].(map[string]any); ok {
				hand = lc["cause"] == "reconcile"
			}
			if hand != (origin == "hand") {
				return true
			}
		}
		if lifecycleQ != "" && states[strOf(v["id"])] != lifecycleQ {
			return true
		}
		if subnet != "" && v["subnet"] != subnet {
			return true
		}
		fields := []string{strOf(v["name"]), strOf(v["mac"])}
		if fx, ok := v["fixed_addresses"].([]string); ok {
			fields = append(fields, fx...)
		}
		return !matchQ(q, fields...)
	})
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if (a["subnet"] == nil) != (b["subnet"] == nil) {
			return b["subnet"] == nil
		}
		if c := ipKey(strOf(a["subnet_label"])).Compare(ipKey(strOf(b["subnet_label"]))); c != 0 {
			return c < 0
		}
		return strOf(a["name"]) < strOf(b["name"])
	})
	list, page := applyPage(list, pg)
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"reservations": list, "page": page})
}

func (s *Server) handleHostGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, _, err := maskedHosts(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	h, err := findHostByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := hostView(mm, defs, h)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	lc, err := s.hostLifecycle(r, r.PathValue("id"))
	if err != nil { // the lifecycle is a side view: never fail the host for it
		s.log.Warn("host lifecycle unavailable", "err_type", errType(err))
		lc = nil
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	v["lifecycle"] = lc
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}
