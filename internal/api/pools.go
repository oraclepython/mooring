package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// failoverName is the keyword of the parameter that names a pool's failover
// peer.
const failoverName = "failover peer"

// poolAt is a pool found directly in a subnet.
type poolAt struct {
	pool  *model.Pool
	sub   subnetAt
	index int // the pool's place in the subnet's Body
}

// poolRangeKey is model's PoolRangeKey.
func poolRangeKey(low, high netip.Addr) string { return model.PoolRangeKey(low, high) }

// findPoolByID returns the pool of m with the given id: entityByID's
// refusals, then the pool among those declared directly in a subnet (the
// API manages no others: 404).
func findPoolByID(m *model.Model, id string) (poolAt, error) {
	it, err := entityByID(m, id, model.KindPool)
	if err != nil {
		return poolAt{}, err
	}
	for _, sa := range findSubnets(m) {
		for i, x := range sa.subnet.Body {
			if p, ok := x.(*model.Pool); ok && p == it {
				return poolAt{p, sa, i}, nil
			}
		}
	}
	return poolAt{}, notFound()
}

func poolPath(id string) string { return "/v1/pools/" + id }

func isPermit(x model.PoolItem) bool { _, ok := x.(*model.Permit); return ok }

func isRange(x model.PoolItem) bool { _, ok := x.(*model.Range); return ok }

func isFailover(x model.PoolItem) bool {
	p, ok := x.(*model.Param)
	return ok && p.Name == failoverName
}

// isPoolStatement is a pool parameter other than the failover peer, which
// has its own field.
func isPoolStatement(x model.PoolItem) bool {
	p, ok := x.(*model.Param)
	return ok && p.Name != failoverName
}

// poolScope is the pool with the given id. Options go after the last
// option, else after the ranges; parameters after the last parameter, else
// after the ranges.
func poolScope(id string) scope[model.PoolItem] {
	return scope[model.PoolItem]{
		path: poolPath(id),
		sum:  func(verb, what string) string { return verb + " " + what + " of pool " + id },
		on: func(m *model.Model, f func([]model.PoolItem) ([]model.PoolItem, error)) (err error) {
			pa, err := findPoolByID(m, id)
			if err != nil {
				return err
			}
			pa.pool.Body, err = f(pa.pool.Body)
			return err
		},
		parseOption: func(path, op, name, value string, late *lateOptions) (*model.Option, error) {
			return parseOptionIn(validate.Pool, path, op, name, value, late)
		},
		parseStatement: func(path, text string) (any, error) { return parsePoolStatement(path, text) },
		insOption: func(b []model.PoolItem, it model.PoolItem) []model.PoolItem {
			return afterAny(b, it, isOption[model.PoolItem], isPoolStatement, isRange)
		},
		insStatement: func(b []model.PoolItem, it model.PoolItem) []model.PoolItem {
			return afterAny(b, it, isPoolStatement, isOption[model.PoolItem], isRange)
		},
	}
}

// afterAny inserts it after the last item of body for which the first of
// preds that matches any item is true, else first.
func afterAny(body []model.PoolItem, it model.PoolItem, preds ...func(model.PoolItem) bool) []model.PoolItem {
	for _, f := range preds {
		if i := slices.IndexFunc(body, f); i >= 0 {
			return insertAfter(body, it, f, nil, false)
		}
	}
	return slices.Insert(body, 0, it)
}

// parsePoolStatement builds a Param of a pool from statement text through
// L2. Permits, ranges, the failover peer and every other kind are refused
// with a message naming where it belongs.
func parsePoolStatement(path, text string) (model.PoolItem, error) {
	it, err := validate.ParseStatement(validate.Pool, text)
	if err != nil {
		return nil, atPath(err, path)
	}
	var msg string
	switch n := it.(type) {
	case *model.Param:
		if n.Name == failoverName {
			msg = "the failover peer is the failover_peer field of the pool"
			break
		}
		if errs := validate.RefuseMasked(path, n); len(errs) > 0 {
			return nil, errs
		}
		return n, nil
	case *model.Permit:
		msg = "allow, deny and ignore lines are the permits field of the pool"
	case *model.Option:
		msg = "options are managed through PUT /v1/pools/{id}/options/{name}"
	case *model.Range:
		msg = "ranges are the ranges field of the pool"
	default:
		msg = "this statement is not managed through /v1/pools/{id}/statements"
	}
	return nil, validate.Errors{{Path: path, Code: validate.CodeWrongKind, Message: msg}}
}

// poolText renders one pool item alone in a pool of a synthetic subnet,
// after the option definitions defs, and returns its text without the final
// ";".
func poolText(mm *model.Model, defs []model.GlobalItem, it model.PoolItem) (string, error) {
	wrap := l2Network
	wrap.Body = []model.SubnetItem{&model.Pool{Body: []model.PoolItem{bareItem(it).(model.PoolItem)}}}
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
	item := lines[min(hdr+4, len(lines)-1):max(len(lines)-2, hdr+4)]
	for i, l := range item {
		item[i] = strings.TrimPrefix(l, "\t\t")
	}
	return strings.TrimSuffix(strings.TrimSpace(strings.Join(item, "\n")), ";"), nil
}

// poolRange is a range of the pool resource.
type poolRange struct {
	Low          string `json:"low"`
	High         string `json:"high,omitempty"`
	DynamicBootp bool   `json:"dynamic_bootp"`
}

// poolView is the pool resource of pa, read from the masked model mm whose
// option definitions are defs.
func poolView(mm *model.Model, defs []model.GlobalItem, pa poolAt) (map[string]any, error) {
	v := map[string]any{"id": pa.pool.ID, "key": poolKey(pa.pool), "subnet": pa.sub.subnet.ID, "subnet_label": subnetKey(pa.sub.subnet), "parent": model.ParentLabel(pa.sub.subnet)}
	ranges := []poolRange{}
	permits := []map[string]any{}
	opts := []globalOption{}
	stmts := []globalStatement{}
	other := []otherItem{}
	peer := ""
	for _, it := range pa.pool.Body {
		switch n := it.(type) {
		case *model.Range:
			ranges = append(ranges, poolRange{Low: n.Low.String(), High: cmpAddr(n.Low, n.High), DynamicBootp: n.DynamicBootp})
			continue
		case *model.Param:
			if n.Name == failoverName {
				if len(n.Args) == 1 {
					peer = valueText(n.Args[0])
				}
				continue
			}
		}
		line, err := poolText(mm, defs, it)
		if err != nil {
			return nil, err
		}
		switch n := it.(type) {
		case *model.Option:
			val := strings.TrimSpace(strings.TrimPrefix(line, string(n.Op)+" "+optionName(n.Space, n.Name)))
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val, Items: optionItems(mm, n), Expression: n.Expr != nil})
		case *model.Permit:
			permits = append(permits, permitView(mm, n, line))
		case *model.Param:
			stmts = append(stmts, newStatement(n.Name, line))
		default:
			other = append(other, otherItem{Kind: kindName(n), Text: line})
		}
	}
	comments := []string{}
	for _, c := range pa.pool.Comments {
		comments = append(comments, c.Text)
	}
	v["ranges"], v["permits"], v["failover_peer"], v["failover_peer_name"] = ranges, permits, nil, peer
	switch {
	case peer == "":
		v["failover_peer"] = ""
	default:
		for _, pe := range findPeers(mm) {
			if string(pe.p.Name) == peer {
				v["failover_peer"] = pe.p.ID
				break
			}
		}
	}
	v["options"], v["statements"], v["comments"], v["other"] = opts, stmts, comments, other
	return v, nil
}

// permitView is the permit n, rendered as line, as the pool resource shows
// it: a members-of permit by its class's id (null when no class has the
// name) and name, any other by its verb and the rest of the line.
func permitView(mm *model.Model, n *model.Permit, line string) map[string]any {
	verb, _, _ := strings.Cut(n.Keyword, " ")
	if strings.HasSuffix(n.Keyword, " members of") && len(n.Args) == 1 {
		name := valueText(n.Args[0])
		v := map[string]any{"permit": verb, "members_of": nil, "class_name": name}
		if ca, ok := findClassByName(mm, name); ok {
			v["members_of"] = ca.c.ID
		}
		return v
	}
	return map[string]any{"permit": verb, "text": strings.TrimPrefix(strings.TrimPrefix(line, verb), " ")}
}

// cmpAddr is the high end of a range as shown: the low address again for a
// single-address range.
func cmpAddr(low, high netip.Addr) string {
	if !high.IsValid() {
		return low.String()
	}
	return high.String()
}

// valueText is the string of a Text value, else its canonical form.
func valueText(v model.Value) string {
	if t, ok := v.(model.Text); ok {
		return string(t)
	}
	return v.Canonical()
}

// poolResource is the view of the pool of m with the given id, or
// {"id": id} when there is none (after a delete).
func poolResource(id string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, _, err := maskedSubnets(m)
		if err != nil {
			return nil, err
		}
		pa, err := findPoolByID(mm, id)
		if err != nil {
			return map[string]any{"id": id}, nil
		}
		return poolView(mm, defs, pa)
	}
}

// poolRequest is the body of POST /v1/pools and PATCH /v1/pools/{id}.
// Ranges, permits, failover_peer, options and statements are whole lists on
// PATCH; the rest is read-only, but for the id and the subnet (a subnet id)
// of a POST.
type poolRequest struct {
	ID           json.RawMessage    `json:"id"`
	Ranges       *[]poolRange       `json:"ranges"`
	Permits      *[]permitBody      `json:"permits"`
	FailoverPeer json.RawMessage    `json:"failover_peer"`
	Options      *[]globalOption    `json:"options"`
	Statements   *[]globalStatement `json:"statements"`
	Key          json.RawMessage    `json:"key"`
	Subnet       json.RawMessage    `json:"subnet"`
	SubnetLabel  json.RawMessage    `json:"subnet_label"`
	Comments     json.RawMessage    `json:"comments"`
	Parent       json.RawMessage    `json:"parent"`
	Other        json.RawMessage    `json:"other"`
}

// permitBody is a permit of a pool request or answer: a class permit
// (permit, members_of, class_name) or another one (permit, text).
type permitBody struct {
	Permit    *string         `json:"permit"`
	MembersOf json.RawMessage `json:"members_of"`
	ClassName json.RawMessage `json:"class_name"` // display-only, ignored
	Text      *string         `json:"text"`
}

// permitSpec is a parsed permit: either item is built (other permits) or
// class is the id of the class a members-of permit names.
type permitSpec struct {
	verb  string
	item  model.PoolItem
	class string
}

// poolFields is a parsed poolRequest.
type poolFields struct {
	id, subnet                              string // POST: the new pool's id and its subnet's
	ranges                                  []*model.Range
	permits, opts, stmts                    []model.PoolItem
	specs                                   []permitSpec // the permits, before the model resolves the class ids
	peer, peerID                            string       // the failover peer's name (resolved in the edit) and id
	rangesSet, permitsSet, peerSet, optsSet bool
	late                                    lateOptions // options parsed when the edit runs
	stmtsSet                                bool
}

// parsePool runs L1 and L2 on a pool body; post takes the id and the subnet.
func parsePool(body []byte, post bool) (poolFields, error) {
	var req poolRequest
	if err := decodeStrict(body, &req); err != nil {
		return poolFields{}, err
	}
	var p poolFields
	var errs validate.Errors
	collect := func(err error) {
		var e validate.Errors
		if errors.As(err, &e) {
			errs = append(errs, e...)
		}
	}
	if post {
		id, err := createID(req.ID, model.KindPool)
		if err != nil {
			return poolFields{}, err
		}
		p.id = id
		if req.Subnet == nil {
			errs = append(errs, validate.FieldError{Path: "subnet", Code: "required", Message: "subnet is required: the id of the subnet to declare the pool in"})
		} else {
			var sid string
			if err := json.Unmarshal(req.Subnet, &sid); err != nil {
				return poolFields{}, badRequest("subnet", "invalid_id", "subnet must be a string: <kind>=<lower-case uuid>")
			}
			if err := checkID("subnet", sid, model.KindSubnet); err != nil {
				return poolFields{}, err
			}
			p.subnet = sid
		}
	}
	for _, ro := range []struct {
		name string
		set  bool
	}{{"id", !post && req.ID != nil}, {"parent", req.Parent != nil}, {"other", req.Other != nil}, {"key", req.Key != nil}, {"subnet", !post && req.Subnet != nil}, {"subnet_label", req.SubnetLabel != nil}} {
		if ro.set {
			errs = append(errs, readOnly(ro.name))
		}
	}
	if req.Comments != nil {
		errs = append(errs, commentsReadOnly())
	}
	if req.Ranges != nil {
		p.rangesSet = true
		for i, r := range *req.Ranges {
			path := "ranges[" + strconv.Itoa(i) + "]"
			lo, err := netip.ParseAddr(r.Low)
			if err != nil || !lo.Is4() {
				errs = append(errs, validate.FieldError{Path: path + ".low", Code: "invalid_address", Message: "low must be an IPv4 address"})
				continue
			}
			hi := lo
			if r.High != "" {
				if hi, err = netip.ParseAddr(r.High); err != nil || !hi.Is4() {
					errs = append(errs, validate.FieldError{Path: path + ".high", Code: "invalid_address", Message: "high must be an IPv4 address"})
					continue
				}
			}
			if hi.Less(lo) {
				errs = append(errs, validate.FieldError{Path: path, Code: "invalid_range", Message: "high must not be below low"})
				continue
			}
			p.ranges = append(p.ranges, &model.Range{DynamicBootp: r.DynamicBootp, Low: lo, High: hi})
		}
	}
	if req.Permits != nil {
		p.permitsSet = true
		for i, pb := range *req.Permits {
			path := "permits[" + strconv.Itoa(i) + "]"
			spec, perrs := parsePermit(path, pb)
			if len(perrs) == 1 && perrs[0].Code == "wrong_kind" && strings.HasSuffix(perrs[0].Path, ".members_of") {
				return p, &draft.Refusal{Status: http.StatusBadRequest, Errors: perrs}
			}
			errs = append(errs, perrs...)
			if len(perrs) == 0 {
				p.specs = append(p.specs, spec)
			}
		}
	}
	if req.FailoverPeer != nil {
		p.peerSet = true
		if string(req.FailoverPeer) != "null" {
			if err := json.Unmarshal(req.FailoverPeer, &p.peerID); err != nil {
				errs = append(errs, validate.FieldError{Path: "failover_peer", Code: "invalid_type", Message: "failover_peer is a failover peer id, \"\" or null to remove it"})
			} else if p.peerID != "" {
				if err := checkID("failover_peer", p.peerID, model.KindFailoverPeer); err != nil {
					return p, err
				}
			}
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
			it, err := parseOptionIn(validate.Pool, "options["+strconv.Itoa(i)+"]", o.Op, optionName(o.Space, o.Name), src, &p.late)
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
			it, err := parsePoolStatement("statements["+strconv.Itoa(i)+"]", src)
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
	for _, l := range []struct {
		items []model.PoolItem
		name  string
	}{{p.opts, "options"}, {p.stmts, "statements"}} {
		dups := repeated(l.items, l.name)
		if len(dups) > 0 {
			return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
		}
	}
	return p, nil
}

// parsePermit is the L1/L2 part of one permit of a request: its verb, its
// members_of or text, at path.
func parsePermit(path string, pb permitBody) (permitSpec, validate.Errors) {
	var spec permitSpec
	if pb.Permit == nil || !slices.Contains([]string{"allow", "deny", "ignore"}, *pb.Permit) {
		return spec, validate.Errors{invalidValue(path+".permit", "permit must be allow, deny or ignore")}
	}
	spec.verb = *pb.Permit
	members := pb.MembersOf != nil && string(pb.MembersOf) != "null"
	if members == (pb.Text != nil) {
		return spec, validate.Errors{invalidValue(path, "a permit has members_of or text")}
	}
	if members {
		var id string
		if json.Unmarshal(pb.MembersOf, &id) != nil {
			return spec, validate.Errors{{Path: path + ".members_of", Code: "invalid_id", Message: "members_of must be a class id: class=<lower-case uuid>"}}
		}
		if err := checkID(path+".members_of", id, model.KindClass); err != nil {
			var r *draft.Refusal
			if errors.As(err, &r) {
				return spec, r.Errors
			}
			return spec, validate.Errors{{Path: path + ".members_of", Code: "invalid_id", Message: err.Error()}}
		}
		if spec.verb == "ignore" {
			return spec, validate.Errors{invalidValue(path+".permit", "a members-of permit is allow or deny")}
		}
		spec.class = id
		return spec, nil
	}
	it, err := validate.ParseStatement(validate.Pool, spec.verb+" "+*pb.Text)
	if err != nil {
		var e validate.Errors
		if errors.As(atPath(err, path+".text"), &e) {
			return spec, e
		}
		return spec, validate.Errors{invalidValue(path+".text", "not a permit")}
	}
	pm, ok := it.(*model.Permit)
	if !ok {
		return spec, validate.Errors{{Path: path + ".text", Code: validate.CodeWrongKind, Message: "a permit is an allow, deny or ignore line"}}
	}
	if strings.HasSuffix(pm.Keyword, " members of") {
		return spec, validate.Errors{invalidValue(path+".text", "a members-of permit names its class by id in members_of")}
	}
	spec.item = pm
	return spec, nil
}

// resolveRefs resolves the class ids of the permits and the failover peer id
// of the request against m, in the edit (a batch may create them first):
// none with that id is a 422 unknown_class or unknown_failover_peer. A
// permit's class_name is display-only: accepted with any value and ignored,
// the class id alone is the reference.
func (p *poolFields) resolveRefs(m *model.Model) error {
	if p.permitsSet {
		items := make([]model.PoolItem, 0, len(p.specs))
		for i, sp := range p.specs {
			if sp.item != nil {
				items = append(items, sp.item)
				continue
			}
			path := "permits[" + strconv.Itoa(i) + "]"
			ca, err := findClassByID(m, sp.class)
			if isNotFound(err) {
				return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: path + ".members_of", Code: "unknown_class", Message: "no class has this id"}}}
			}
			if err != nil {
				return err
			}
			name := string(ca.c.Name)
			items = append(items, &model.Permit{Keyword: sp.verb + " members of", Args: []model.Value{model.Text(name)}})
		}
		if dups := repeatedPermits(items, "permits"); len(dups) > 0 {
			return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
		}
		p.permits = items
	}
	if p.peerSet {
		p.peer = ""
		if p.peerID != "" {
			pa, err := findPeerByID(m, p.peerID)
			if isNotFound(err) {
				return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "failover_peer", Code: "unknown_failover_peer", Message: "no failover peer has this id"}}}
			}
			if err != nil {
				return err
			}
			p.peer = string(pa.p.Name)
		}
	}
	return nil
}

// firstKey is the key of the first range of the request, "" without one.
func (p poolFields) firstKey() string {
	if len(p.ranges) == 0 {
		return ""
	}
	return poolRangeKey(p.ranges[0].Low, p.ranges[0].High)
}

// setRanges replaces the ranges of body by rs, at the first old range's
// place (else after the failover peer and permits). A range keeps the
// comments of the old one at its index, and a single address written
// without a high end stays so.
func setRanges(body []model.PoolItem, rs []*model.Range) []model.PoolItem {
	first := -1
	var old []*model.Range
	var out []model.PoolItem
	for _, x := range body {
		if r, ok := x.(*model.Range); ok {
			if first < 0 {
				first = len(out)
			}
			old = append(old, r)
			continue
		}
		out = append(out, x)
	}
	if first < 0 {
		first = 0
		for i, x := range out {
			if isPermit(x) || isFailover(x) {
				first = i + 1
			}
		}
	}
	for i, r := range rs {
		if i < len(old) {
			r.Comments = slices.Clone(old[i].Comments)
			if r.High == r.Low && old[i].Low == r.Low && !old[i].High.IsValid() {
				r.High = netip.Addr{}
			}
		}
	}
	for i, r := range rs {
		out = slices.Insert(out, first+i, model.PoolItem(r))
	}
	return out
}

// apply sets the fields the request carries on the pool.
func (p poolFields) apply(pl *model.Pool, sc scope[model.PoolItem]) {
	if p.rangesSet {
		pl.Body = setRanges(pl.Body, slices.Clone(p.ranges))
	}
	if p.peerSet {
		var peer []model.PoolItem
		if p.peer != "" {
			peer = []model.PoolItem{&model.Param{Name: failoverName, Args: []model.Value{model.Text(p.peer)}}}
		}
		pl.Body = replaceItems(pl.Body, isFailover, peer, func(b []model.PoolItem, it model.PoolItem) []model.PoolItem {
			return slices.Insert(b, 0, it)
		})
	}
	if p.permitsSet {
		pl.Body = replaceItems(pl.Body, isPermit, p.permits, func(b []model.PoolItem, it model.PoolItem) []model.PoolItem {
			return insertAfter(b, it, isPermit, isFailover, false)
		})
	}
	if p.optsSet {
		pl.Body = replaceItems(pl.Body, isOption[model.PoolItem], p.opts, sc.insOption)
	}
	if p.stmtsSet {
		pl.Body = replaceItems(pl.Body, isPoolStatement, p.stmts, sc.insStatement)
	}
}

// poolPost is the edit of POST /v1/pools, with the new pool's id (the one
// sent, else a new one): a pool in the subnet the body names, after the
// subnet's last pool (else before its first host, else last), holding the
// failover peer, permits, ranges, options and parameters as given. An id an
// entity already has is a 409 id_taken, a pool whose first range is another
// pool's in the subnet a 409 exists, an id no subnet has a 422
// unknown_subnet; overlaps, ranges outside the subnet, a pool without a
// range and an unknown peer are L3's.
func poolPost(body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parsePool(body, true)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	key := p.firstKey()
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/pools", Summary: "add pool " + key + " to subnet " + p.subnet}
	return func(m *model.Model) error {
		if model.IDTaken(m, p.id) {
			return idTaken()
		}
		sa, err := findSubnetByID(m, p.subnet)
		if isNotFound(err) {
			return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "subnet", Code: "unknown_subnet", Message: "no subnet has this id"}}}
		}
		if err != nil {
			return err
		}
		if key != "" && slices.ContainsFunc(sa.subnet.Body, func(x model.SubnetItem) bool {
			q, ok := x.(*model.Pool)
			return ok && poolKey(q) == key
		}) {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "ranges", Code: "exists", Message: "a pool with this first range is already declared in the subnet"}}}
		}
		pl := &model.Pool{ID: p.id}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		if err := p.resolveRefs(m); err != nil {
			return err
		}
		p.apply(pl, poolScope(p.id))
		at := len(sa.subnet.Body)
		if i := slices.IndexFunc(sa.subnet.Body, func(x model.SubnetItem) bool { _, ok := x.(*model.Host); return ok }); i >= 0 {
			at = i
		}
		for i, it := range sa.subnet.Body {
			if _, ok := it.(*model.Pool); ok {
				at = i + 1
			}
		}
		sa.subnet.Body = slices.Insert(sa.subnet.Body, at, model.SubnetItem(pl))
		return nil
	}, desc, p.id, nil
}

// editPoolPatch is the edit of PATCH /v1/pools/{id}: whole-list
// replacement of the fields the body carries, in place. The pool keeps its
// id when its first range changes.
func editPoolPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	p, err := parsePool(body, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	sc := poolScope(id)
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: poolPath(id), Summary: "edit pool " + id}
	return func(m *model.Model) error {
		pa, err := findPoolByID(m, id)
		if err != nil {
			return err
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		if err := p.resolveRefs(m); err != nil {
			return err
		}
		p.apply(pa.pool, sc)
		return nil
	}, desc, nil
}

// editPoolDelete is the edit of DELETE /v1/pools/{id}. A pool holds no
// resources of its own, so there is nothing to refuse; L3 judges the rest
// (an empty subnet is fine).
func editPoolDelete(id string) (func(*model.Model) error, draft.ChangeDesc, error) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: poolPath(id), Summary: "delete pool " + id}
	return func(m *model.Model) error {
		pa, err := findPoolByID(m, id)
		if err != nil {
			return err
		}
		if err := regionDefinesCalled(m, pa.pool); err != nil {
			return err
		}
		pa.sub.subnet.Body = slices.Delete(pa.sub.subnet.Body, pa.index, pa.index+1)
		return nil
	}, desc, nil
}

// handlePoolList is GET /v1/pools: every pool declared directly in a
// subnet, in model order; ?subnet=<id> keeps one subnet's.
func (s *Server) handlePoolList(w http.ResponseWriter, r *http.Request) {
	pg, err := parsePage(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	want := r.URL.Query().Get("subnet")
	filter := want != ""
	if filter {
		if err := checkID("subnet", want, model.KindSubnet); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	mm, defs, subnets, err := maskedSubnets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
	for _, sa := range subnets {
		if filter && sa.subnet.ID != want {
			continue
		}
		for i, it := range sa.subnet.Body {
			if p, ok := it.(*model.Pool); ok {
				v, err := poolView(mm, defs, poolAt{p, sa, i})
				if err != nil {
					s.fail(w, r, err)
					return
				}
				list = append(list, v)
			}
		}
	}
	q := r.URL.Query().Get("q")
	cidr := subnetCIDRFunc(m)
	list = slices.DeleteFunc(list, func(v map[string]any) bool {
		fields := []string{strOf(v["subnet_label"]), cidr(strOf(v["subnet"]))}
		if rs, ok := v["ranges"].([]poolRange); ok {
			for _, rg := range rs {
				fields = append(fields, rg.Low, rg.High)
			}
		}
		return !matchQ(q, fields...)
	})
	firstLow := func(v map[string]any) string {
		if rs, ok := v["ranges"].([]poolRange); ok && len(rs) > 0 {
			return rs[0].Low
		}
		return ""
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if c := ipKey(strOf(a["subnet_label"])).Compare(ipKey(strOf(b["subnet_label"]))); c != 0 {
			return c < 0
		}
		return ipKey(firstLow(a)).Compare(ipKey(firstLow(b))) < 0
	})
	list, page := applyPage(list, pg)
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"pools": list, "page": page})
}

func (s *Server) handlePoolGet(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, _, err := maskedSubnets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pa, err := findPoolByID(mm, r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := poolView(mm, defs, pa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.withLastChange(r.Context(), v, r.PathValue("id"))
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// poolEntity is the batch entity of a pool: not nested under the subnet's,
// so deleting a pool and then its subnet in one batch is not "touching what
// was deleted".
func poolEntity(id string) string { return "pool/" + id }

// poolView0 answers with the pool whose id is the first path value, or (a
// POST) the one the operation created.
func poolView0(pv []string, op plannedOp) func(*model.Model) (map[string]any, error) {
	if len(pv) > 0 {
		return poolResource(pv[0])
	}
	return poolResource(strings.TrimPrefix(op.target.entity, "pool/"))
}

// poolLocation is the Location of a created pool.
func poolLocation(op plannedOp) string {
	return poolPath(strings.TrimPrefix(op.target.entity, "pool/"))
}
