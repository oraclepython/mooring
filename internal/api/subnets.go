package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// RegisterSubnets registers the subnet routes and the pool routes (pools
// are flat: /v1/pools, each by id).
func (s *Server) RegisterSubnets() {
	s.HandleFunc("GET /v1/subnets", s.handleSubnetList)
	s.HandleFunc("GET /v1/subnets/{id}", s.handleSubnetGet)
	s.registerWrites("/v1/subnets")
	s.HandleFunc("GET /v1/pools", s.handlePoolList)
	s.HandleFunc("GET /v1/pools/{id}", s.handlePoolGet)
	s.registerWrites("/v1/pools")
}

// subnetAt is a subnet found in a model: the subnet, the key path of its
// enclosing region and its place in that region's Body.
type subnetAt struct {
	subnet *model.Subnet
	parent string
	body   reflect.Value
	index  int
}

// findSubnets returns every subnet of m wherever it is declared (top level,
// shared networks, groups), in model order.
func findSubnets(m *model.Model) []subnetAt {
	var out []subnetAt
	walkRegions(m, func(it any, parent string, body reflect.Value, i int) bool {
		sn, ok := it.(*model.Subnet)
		if ok {
			out = append(out, subnetAt{sn, parent, body, i})
		}
		return !ok
	})
	return out
}

// prefixLen is the prefix length of the IPv4 netmask mask; ok is false for
// a mask that is not contiguous.
func prefixLen(mask netip.Addr) (int, bool) {
	ones, bits := net.IPMask(mask.AsSlice()).Size()
	return ones, bits != 0
}

// subnetKey is the subnet's label, "<network>_<prefix>"
// (model.SubnetKey), shown in answers and summaries; no path takes it.
func subnetKey(sn *model.Subnet) string { return model.SubnetKey(sn) }

// maskOf is model's MaskOf.
func maskOf(n int) netip.Addr { return model.MaskOf(n) }

// findSubnetByID returns the subnet of m with the given id: entityByID's
// refusals, then the subnet's place in m.
func findSubnetByID(m *model.Model, id string) (subnetAt, error) {
	it, err := entityByID(m, id, model.KindSubnet)
	if err != nil {
		return subnetAt{}, err
	}
	for _, sa := range findSubnets(m) {
		if sa.subnet == it {
			return sa, nil
		}
	}
	return subnetAt{}, notFound()
}

func subnetPath(id string) string { return "/v1/subnets/" + id }

// subnetScope is the subnet with the given id, wherever it is declared:
// options and statements are placed after the last of their kind, else
// first. Summaries name it by id (the pipeline words it by key).
func subnetScope(id string) scope[model.SubnetItem] {
	return scope[model.SubnetItem]{
		path: subnetPath(id),
		sum:  func(verb, what string) string { return verb + " " + what + " of subnet " + id },
		on: func(m *model.Model, f func([]model.SubnetItem) ([]model.SubnetItem, error)) (err error) {
			sa, err := findSubnetByID(m, id)
			if err != nil {
				return err
			}
			sa.subnet.Body, err = f(sa.subnet.Body)
			return err
		},
		parseOption: func(path, op, name, value string, late *lateOptions) (*model.Option, error) {
			return parseOptionIn(validate.Subnet, path, op, name, value, late)
		},
		parseStatement: func(path, text string) (any, error) { return parseSubnetStatement(path, text) },
		insOption:      firstOrAfter(isOption[model.SubnetItem]),
		insStatement:   firstOrAfter(isStatement[model.SubnetItem]),
	}
}

// firstOrAfter is the inserter that places an item after the last item for
// which same is true, else first.
func firstOrAfter[T any](same func(T) bool) func([]T, T) []T {
	return func(b []T, it T) []T { return insertAfter(b, it, same, nil, false) }
}

// parseSubnetStatement builds a Param or Permit of a subnet from statement
// text through L2. Any other kind is refused with a message naming where it
// belongs.
func parseSubnetStatement(path, text string) (model.SubnetItem, error) {
	it, err := validate.ParseStatement(validate.Subnet, text)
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
		msg = "options are managed through PUT /v1/subnets/{id}/options/{name}"
	case *model.Range:
		msg = "ranges are managed through the subnet's pools"
	default:
		msg = "this statement is not managed through /v1/subnets/{id}/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// poolKey is model's PoolKey: a pool's first range, "low-high".
func poolKey(p *model.Pool) string { return model.PoolKey(p) }

// l2Network is the synthetic subnet a subnet item is rendered alone in.
var l2Network = model.Subnet{Network: netip.AddrFrom4([4]byte{192, 0, 2, 0}), Netmask: maskOf(24)}

// subnetView is the subnet resource of sa, read from the masked model mm
// whose option definitions are defs. A netmask CIDR cannot express shows
// network as an address and netmask beside it.
func subnetView(mm *model.Model, defs []model.GlobalItem, sa subnetAt) (map[string]any, error) {
	sn := sa.subnet
	// text renders it, without comments, alone in a subnet after the option
	// definitions and returns its lines, unindented, without the final ";".
	text := func(it model.SubnetItem) (string, error) {
		wrap := l2Network
		wrap.Body = []model.SubnetItem{bareItem(it).(model.SubnetItem)}
		out, err := render.Render(&model.Model{Version: mm.Version, Global: &model.Global{Body: append(slices.Clone(defs), &wrap)}})
		if err != nil {
			return "", err
		}
		lines := strings.Split(strings.TrimSpace(string(out)), "\n")
		hdr := len(lines) - 1
		hd := "subnet " + wrap.Network.String() + " netmask " + wrap.Netmask.String()
		for hdr > 0 && lines[hdr] != hd {
			hdr--
		}
		item := lines[min(hdr+2, len(lines)-1) : len(lines)-1]
		for i, l := range item {
			item[i] = strings.TrimPrefix(l, "\t")
		}
		return strings.TrimSuffix(strings.TrimSpace(strings.Join(item, "\n")), ";"), nil
	}
	v := map[string]any{"id": sn.ID, "key": model.SubnetKey(sn), "network": sn.Network.String(), "parent": model.ParentLabel(model.ParentOf(mm, sn))}
	if n, ok := prefixLen(sn.Netmask); ok {
		v["network"] = sn.Network.String() + "/" + strconv.Itoa(n)
	} else {
		v["netmask"] = sn.Netmask.String()
	}
	opts := []globalOption{}
	stmts := []globalStatement{}
	other := []otherItem{}
	pools := []map[string]string{}
	for _, it := range sn.Body {
		switch n := it.(type) {
		case *model.Pool:
			pools = append(pools, map[string]string{"id": n.ID, "key": poolKey(n)})
		case *model.Host:
			// A reservation, managed through /v1/reservations.
		case *model.Option:
			line, err := text(n)
			if err != nil {
				return nil, err
			}
			val := strings.TrimSpace(strings.TrimPrefix(line, string(n.Op)+" "+optionName(n.Space, n.Name)))
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val, Items: optionItems(mm, n), Expression: n.Expr != nil})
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
	for _, c := range sn.Comments {
		comments = append(comments, c.Text)
	}
	v["options"], v["statements"], v["comments"], v["other"], v["pools"] = opts, stmts, comments, other, pools
	return v, nil
}

// maskedSubnets is the masked copy of m, its option definitions and its
// subnets.
func maskedSubnets(m *model.Model) (*model.Model, []model.GlobalItem, []subnetAt, error) {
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
	return mm, defs, findSubnets(mm), nil
}

// subnetResource is the view of the subnet of m with the given id, or
// {"id": id} when there is none (after a delete).
func subnetResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, _, err := maskedSubnets(m)
		if err != nil {
			return nil, err
		}
		sa, err := findSubnetByID(mm, id)
		if err != nil {
			return goneSubnet(id), nil
		}
		return subnetView(mm, defs, sa)
	}
}

// goneSubnet is the answer naming a subnet no longer declared.
func goneSubnet(id string) map[string]any { return map[string]any{"id": id} }

// subnetView0 answers with the subnet whose id is the first path value.
func subnetView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return subnetResource(pv[0])
}

// subnetRequest is the body of POST and PATCH /v1/subnets. Network is the
// subnet's identity: CIDR on POST, read-only on PATCH. A netmask CIDR cannot
// express cannot be written.
type subnetRequest struct {
	ID         json.RawMessage    `json:"id"`
	Key        json.RawMessage    `json:"key"`
	Network    *string            `json:"network"`
	Options    *[]globalOption    `json:"options"`
	Statements *[]globalStatement `json:"statements"`
	Comments   json.RawMessage    `json:"comments"`
	Parent     json.RawMessage    `json:"parent"`
	Other      json.RawMessage    `json:"other"`
	Pools      json.RawMessage    `json:"pools"`
}

// subnetFields is a parsed subnetRequest.
type subnetFields struct {
	id                string // POST: the new subnet's id
	network, mask     netip.Addr
	opts, stmts       []model.SubnetItem
	optsSet, stmtsSet bool
	late              lateOptions // options parsed when the edit runs
	parent            *parentRef  // the region to declare the subnet in
}

// parseSubnet runs L1 and L2 on a subnet body; post allows network.
func parseSubnet(body []byte, post bool) (subnetFields, error) {
	var req subnetRequest
	if err := decodeStrict(body, &req); err != nil {
		return subnetFields{}, err
	}
	var p subnetFields
	var errs validate.Errors
	collect := func(err error) {
		var e validate.Errors
		if errors.As(err, &e) {
			errs = append(errs, e...)
		}
	}
	if post {
		id, err := createID(req.ID, model.KindSubnet)
		if err != nil {
			return subnetFields{}, err
		}
		p.id = id
	}
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"key", req.Key != nil}, {"other", req.Other != nil}, {"pools", req.Pools != nil}, {"network", !post && req.Network != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	var perr validate.Errors
	p.parent, perr = parseParent(req.Parent)
	errs = append(errs, perr...)
	if post {
		pf, err := netip.ParsePrefix(deref(req.Network))
		switch {
		case req.Network == nil:
			errs = append(errs, validate.FieldError{Path: "network", Code: "required", Message: "network is required"})
		case err != nil || !pf.Addr().Is4():
			errs = append(errs, validate.FieldError{Path: "network", Code: "invalid_network", Message: "network must be an IPv4 network in CIDR form, e.g. 192.0.2.0/24"})
		default:
			// Host bits are kept: L3 refuses them as S-subnet-mask.
			p.network, p.mask = pf.Addr(), maskOf(pf.Bits())
		}
	}
	if req.Options != nil {
		p.optsSet = true
		for i, o := range *req.Options {
			src, err := optionSource("options["+strconv.Itoa(i)+"]", o.Value, o.Items)
			if err != nil {
				collect(err)
				continue
			}
			it, err := parseOptionIn(validate.Subnet, "options["+strconv.Itoa(i)+"]", o.Op, optionName(o.Space, o.Name), src, &p.late)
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
			it, err := parseSubnetStatement("statements["+strconv.Itoa(i)+"]", src)
			if err != nil {
				collect(err)
				continue
			}
			p.stmts = append(p.stmts, it)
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

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// apply replaces the subnet's options and, or, statements in place.
func (p subnetFields) apply(sn *model.Subnet) {
	sc := subnetScope("")
	if p.optsSet {
		sn.Body = replaceItems(sn.Body, isOption[model.SubnetItem], p.opts, sc.insOption)
	}
	if p.stmtsSet {
		sn.Body = replaceItems(sn.Body, isStatement[model.SubnetItem], p.stmts, sc.insStatement)
	}
}

// placeSubnet inserts sn at the top level after the top-level subnet with
// the nearest lower network, else before the first top-level subnet, else
// at the end. Only top-level subnets are considered: subnets inside shared
// networks or groups are neither neighbours nor insertion points, as POST
// creates at the top level only.
func placeSubnet(g *model.Global, sn *model.Subnet) {
	best, first := -1, -1
	var bestNet netip.Addr
	for i, it := range g.Body {
		x, ok := it.(*model.Subnet)
		if !ok {
			continue
		}
		if first < 0 {
			first = i
		}
		if x.Network.Less(sn.Network) && (best < 0 || !x.Network.Less(bestNet)) {
			best, bestNet = i, x.Network
		}
	}
	at := best + 1
	if best < 0 {
		at = first
	}
	if at < 0 {
		at = len(g.Body)
	}
	g.Body = slices.Insert(g.Body, at, model.GlobalItem(sn))
}

// subnetPost is the edit of POST /v1/subnets, with the new subnet's id (the
// one sent, else a new one): a new top-level subnet placed by placeSubnet;
// an id an entity already has is a 409 id_taken, a subnet with the same
// network and netmask a 409 exists. Overlaps and host bits are L3's
// (S-subnet-overlap, S-subnet-mask).
func subnetPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parseSubnet(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	sn := &model.Subnet{ID: p.id, Network: p.network, Netmask: p.mask}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/subnets", Summary: "add subnet " + subnetKey(sn)}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		if slices.ContainsFunc(findSubnets(m), func(sa subnetAt) bool {
			return sa.subnet.Network == sn.Network && sa.subnet.Netmask == sn.Netmask
		}) {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "network", Code: "exists", Message: "a subnet with this network and netmask is already declared"}}}
		}
		c := *sn
		if err := p.late.resolve(m); err != nil {
			return err
		}
		p.apply(&c)
		r, err := parentRegion(m, p.parent, &c)
		if err != nil {
			return err
		}
		return placeIn(r, &c)
	}, desc, p.id, nil
}

// isNotFound reports whether err is the 404 refusal.
func isNotFound(err error) bool {
	var r *draft.Refusal
	return errors.As(err, &r) && r.Status == http.StatusNotFound
}

// editSubnetPatch is the edit of PATCH /v1/subnets/{id}: whole-list
// replacement of the options and, or, the statements, in place.
func editSubnetPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parseSubnet(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: subnetPath(id), Summary: "edit subnet " + id}
	if p.parent != nil {
		desc.Summary += "; move to " + p.parent.String()
	}
	return func(m *model.Model) error {
		sa, err := findSubnetByID(m, id)
		if err != nil {
			return err
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		p.apply(sa.subnet)
		if p.parent != nil {
			return moveTo(m, sa.subnet, sa.body, sa.index, *p.parent)
		}
		return nil
	}, desc, nil
}

// namesLimit caps the names one refusal message lists.
const namesLimit = 10

// listNames joins names, at most namesLimit of them.
func listNames(names []string) string {
	if len(names) <= namesLimit {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:namesLimit], ", ") + " and " + strconv.Itoa(len(names)-namesLimit) + " more"
}

// editSubnetDelete is the edit of DELETE /v1/subnets/{id}. A subnet that
// holds pools or hosts, or that hosts are placed in by address
// (semantic.HostSubnet), is refused with a 409 naming them: a delete never
// cascades. A batch deleting those first succeeds.
func editSubnetDelete(id string) (func(*model.Model) error, draft.ChangeDesc, error) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: subnetPath(id), Summary: "delete subnet " + id}
	return func(m *model.Model) error {
		sa, err := findSubnetByID(m, id)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, sa.subnet); err != nil {
			return err
		}
		var pools, hosts []string
		for _, it := range sa.subnet.Body {
			if p, ok := it.(*model.Pool); ok {
				pools = append(pools, cmp.Or(poolKey(p), "(a pool without a range)"))
			}
		}
		inside := findHosts(&model.Model{Global: &model.Global{Body: []model.GlobalItem{sa.subnet}}})
		for _, h := range findHosts(m) {
			placed, ok := semantic.HostSubnet(m, h.host)
			if ok && placed == sa.subnet || slices.ContainsFunc(inside, func(x hostAt) bool { return x.host == h.host }) {
				hosts = append(hosts, h.host.Name)
			}
		}
		var errs validate.Errors
		if len(pools) > 0 {
			errs = append(errs, validate.FieldError{Path: "pools", Code: "not_empty", Message: "the subnet still holds pools: " + listNames(pools)})
		}
		if len(hosts) > 0 {
			errs = append(errs, validate.FieldError{Path: "hosts", Code: "not_empty", Message: "hosts are placed in the subnet: " + listNames(hosts)})
		}
		if len(errs) > 0 {
			return &draft.Refusal{Status: http.StatusConflict, Errors: errs}
		}
		removeAt(sa.body, sa.index)
		return nil
	}, desc, nil
}

func (s *Server) handleSubnetList(w http.ResponseWriter, r *http.Request) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, subnets, err := maskedSubnets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.store.Leases(r.Context(), "")
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	usage := subnetUsage(m, rows, time.Now())
	list := []map[string]any{}
	for _, sa := range subnets {
		v, err := subnetView(mm, defs, sa)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		v["usage"] = usage[sa.subnet.ID]
		list = append(list, v)
	}
	q := r.URL.Query().Get("q")
	list = slices.DeleteFunc(list, func(v map[string]any) bool { return !matchQ(q, strOf(v["network"])) })
	sort.SliceStable(list, func(i, j int) bool {
		return ipKey(strOf(list[i]["network"])).Compare(ipKey(strOf(list[j]["network"]))) < 0
	})
	list, page := applyPage(list, pg)
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"subnets": list, "page": page})
}

func (s *Server) handleSubnetGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, _, err := maskedSubnets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sa, err := findSubnetByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := subnetView(mm, defs, sa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	rows, err := s.store.Leases(r.Context(), "")
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v["usage"] = subnetUsage(m, rows, time.Now())[sa.subnet.ID]
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// subnetLocation is the Location of a created subnet.
func subnetLocation(op plannedOp) string {
	return subnetPath(strings.TrimPrefix(op.target.entity, "subnet/"))
}
