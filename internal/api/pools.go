package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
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

// poolRangeKey is the key of the range low-high: "low-high", with a single
// address (high not valid) written "low-low".
func poolRangeKey(low, high netip.Addr) string {
	if !high.IsValid() {
		high = low
	}
	return low.String() + "-" + high.String()
}

// canonPoolKey is the canonical spelling of a URL pool key ("a" is "a-a"),
// or key itself when it is not one.
func canonPoolKey(key string) string {
	a, b, found := strings.Cut(key, "-")
	lo, err1 := netip.ParseAddr(a)
	if !found {
		b = a
	}
	hi, err2 := netip.ParseAddr(b)
	if err1 != nil || err2 != nil || !lo.Is4() || !hi.Is4() {
		return key
	}
	return poolRangeKey(lo, hi)
}

// findPool returns the pool of the subnet with key netKey whose first range
// has key; the subnet and the pool must both exist (404).
func findPool(m *model.Model, netKey, key string) (poolAt, error) {
	sa, err := findSubnet(m, netKey)
	if err != nil {
		return poolAt{}, err
	}
	key = canonPoolKey(key)
	for i, it := range sa.subnet.Body {
		if p, ok := it.(*model.Pool); ok && poolKey(p) == key && key != "" {
			return poolAt{p, sa, i}, nil
		}
	}
	return poolAt{}, notFound()
}

func poolPath(netKey, key string) string {
	return subnetPath(netKey) + "/pools/" + url.PathEscape(key)
}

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

// poolScope is the pool with first range key in the subnet netKey. Options
// go after the last option, else after the ranges; parameters after the
// last parameter, else after the ranges.
func poolScope(netKey, key string) scope[model.PoolItem] {
	netKey, key = canonKey(netKey), canonPoolKey(key)
	return scope[model.PoolItem]{
		path: poolPath(netKey, key),
		sum:  func(verb, what string) string { return verb + " " + what + " of pool " + key + " in subnet " + netKey },
		on: func(m *model.Model, f func([]model.PoolItem) ([]model.PoolItem, error)) (err error) {
			pa, err := findPool(m, netKey, key)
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
		msg = "options are managed through PUT /v1/subnets/{net}/pools/{range}/options/{name}"
	case *model.Range:
		msg = "ranges are the ranges field of the pool"
	default:
		msg = "this statement is not managed through /v1/subnets/{net}/pools/{range}/statements"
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

// regionPath is the key path of the subnet in its region, as the comment
// anchors spell it.
func regionPath(sa subnetAt) string {
	seg := model.Segment(sa.subnet)
	n := 0
	for i := range sa.index {
		if it := sa.body.Index(i); !it.IsNil() && model.Segment(it.Interface()) == seg {
			n++
		}
	}
	return fmt.Sprintf("%s/%s#%d", sa.parent, seg, n)
}

// poolView is the pool resource of pa, read from the masked model mm whose
// option definitions are defs.
func poolView(mm *model.Model, defs []model.GlobalItem, pa poolAt) (map[string]any, error) {
	v := map[string]any{"key": poolKey(pa.pool), "subnet": goneSubnet(subnetKey(pa.sub.subnet))["network"], "parent": regionPath(pa.sub)}
	ranges := []poolRange{}
	permits := []string{}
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
			opts = append(opts, globalOption{Space: n.Space, Name: n.Name, Op: string(n.Op), Value: val})
		case *model.Permit:
			permits = append(permits, line)
		case *model.Param:
			stmts = append(stmts, globalStatement{Keyword: n.Name, Text: line})
		default:
			other = append(other, otherItem{Kind: kindName(n), Text: line})
		}
	}
	comments := []string{}
	for _, c := range pa.pool.Comments {
		comments = append(comments, c.Text)
	}
	v["ranges"], v["permits"], v["failover_peer"] = ranges, permits, peer
	v["options"], v["statements"], v["comments"], v["other"] = opts, stmts, comments, other
	return v, nil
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

// poolResource is the view of the pool of m, or gonePool when there is
// none (after a delete).
func poolResource(netKey, key string) func(*model.Model) (map[string]any, error) {
	return func(m *model.Model) (map[string]any, error) {
		mm, defs, _, err := maskedSubnets(m)
		if err != nil {
			return nil, err
		}
		pa, err := findPool(mm, netKey, key)
		if err != nil {
			return map[string]any{"key": key, "subnet": goneSubnet(netKey)["network"]}, nil
		}
		return poolView(mm, defs, pa)
	}
}

// poolRequest is the body of POST and PATCH …/pools. Ranges, permits,
// failover_peer, options and statements are whole lists on PATCH; the rest
// is read-only.
type poolRequest struct {
	Ranges       *[]poolRange       `json:"ranges"`
	Permits      *[]string          `json:"permits"`
	FailoverPeer json.RawMessage    `json:"failover_peer"`
	Options      *[]globalOption    `json:"options"`
	Statements   *[]globalStatement `json:"statements"`
	Key          json.RawMessage    `json:"key"`
	Subnet       json.RawMessage    `json:"subnet"`
	Comments     json.RawMessage    `json:"comments"`
	Parent       json.RawMessage    `json:"parent"`
	Other        json.RawMessage    `json:"other"`
}

// poolFields is a parsed poolRequest.
type poolFields struct {
	ranges                                  []*model.Range
	permits, opts, stmts                    []model.PoolItem
	peer                                    string
	rangesSet, permitsSet, peerSet, optsSet bool
	late                                    lateOptions // options parsed when the edit runs
	stmtsSet                                bool
}

// parsePool runs L1 and L2 on a pool body.
func parsePool(body []byte) (poolFields, error) {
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
	for _, ro := range []struct {
		name string
		set  bool
	}{{"parent", req.Parent != nil}, {"other", req.Other != nil}, {"key", req.Key != nil}, {"subnet", req.Subnet != nil}} {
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
		for i, text := range *req.Permits {
			path := "permits[" + strconv.Itoa(i) + "]"
			it, err := validate.ParseStatement(validate.Pool, text)
			if err != nil {
				collect(atPath(err, path))
				continue
			}
			pm, ok := it.(*model.Permit)
			if !ok {
				errs = append(errs, validate.FieldError{Path: path, Code: validate.CodeWrongKind, Message: "a permit is an allow, deny or ignore line"})
				continue
			}
			p.permits = append(p.permits, pm)
		}
	}
	if req.FailoverPeer != nil {
		p.peerSet = true
		if string(req.FailoverPeer) != "null" {
			if err := json.Unmarshal(req.FailoverPeer, &p.peer); err != nil {
				errs = append(errs, validate.FieldError{Path: "failover_peer", Code: "invalid_type", Message: "failover_peer is a peer name, \"\" or null to remove it"})
			} else if p.peer == model.Redacted {
				errs = append(errs, validate.FieldError{Path: "failover_peer", Code: validate.CodeMaskedSecret, Message: "the value is the masked placeholder"})
			}
		}
	}
	if req.Options != nil {
		p.optsSet = true
		for i, o := range *req.Options {
			it, err := parseOptionIn(validate.Pool, "options["+strconv.Itoa(i)+"]", o.Op, optionName(o.Space, o.Name), o.Value, &p.late)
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
			it, err := parsePoolStatement("statements["+strconv.Itoa(i)+"]", st.Text)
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
	}{{p.permits, "permits"}, {p.opts, "options"}, {p.stmts, "statements"}} {
		dups := repeated(l.items, l.name)
		if l.name == "permits" {
			dups = repeatedPermits(l.items, l.name)
		}
		if len(dups) > 0 {
			return p, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: dups}
		}
	}
	return p, nil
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

// poolPost is the edit of POST /v1/subnets/{net}/pools, with the new pool's
// key: a pool after the subnet's last pool (else before its first host, else
// last) holding the failover peer, permits, ranges, options and parameters
// as given. A pool whose first range is another pool's is a 409; overlaps,
// ranges outside the subnet, a pool without a range and an unknown peer are
// L3's.
func poolPost(netKey string, body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parsePool(body)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	key := p.firstKey()
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: subnetPath(netKey) + "/pools", Summary: "add pool " + key + " to subnet " + netKey}
	return func(m *model.Model) error {
		sa, err := findSubnet(m, netKey)
		if err != nil {
			return err
		}
		if _, err := findPool(m, netKey, key); err == nil && key != "" {
			return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "ranges", Code: "exists", Message: "a pool with this first range is already declared in the subnet"}}}
		}
		pl := &model.Pool{}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		p.apply(pl, poolScope(netKey, key))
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
	}, desc, key, nil
}

// editPoolPatch is the edit of PATCH …/pools/{range}: whole-list
// replacement of the fields the body carries, in place, with the pool's
// key after the edit. Changing the first range changes the key.
func editPoolPatch(netKey, key string, body []byte) (func(*model.Model) error, draft.ChangeDesc, string, error) {
	p, err := parsePool(body)
	if err != nil {
		return nil, draft.ChangeDesc{}, "", err
	}
	newKey := key
	if p.rangesSet {
		newKey = p.firstKey()
	}
	sc := poolScope(netKey, key)
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: poolPath(netKey, key), Summary: "edit pool " + key + " of subnet " + netKey}
	return func(m *model.Model) error {
		pa, err := findPool(m, netKey, key)
		if err != nil {
			return err
		}
		if err := p.late.resolve(m); err != nil {
			return err
		}
		p.apply(pa.pool, sc)
		return nil
	}, desc, newKey, nil
}

// editPoolDelete is the edit of DELETE …/pools/{range}. A pool holds no
// resources of its own, so there is nothing to refuse; L3 judges the rest
// (an empty subnet is fine).
func editPoolDelete(netKey, key string) (func(*model.Model) error, draft.ChangeDesc, error) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: poolPath(netKey, key), Summary: "delete pool " + key + " of subnet " + netKey}
	return func(m *model.Model) error {
		pa, err := findPool(m, netKey, key)
		if err != nil {
			return err
		}
		pa.sub.subnet.Body = slices.Delete(pa.sub.subnet.Body, pa.index, pa.index+1)
		return nil
	}, desc, nil
}

func (s *Server) handlePoolList(w http.ResponseWriter, r *http.Request) {
	m, tag, ok := s.readModel(w, r)
	if !ok {
		return
	}
	mm, defs, _, err := maskedSubnets(m)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sa, err := findSubnet(mm, r.PathValue("net"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	list := []map[string]any{}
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
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, map[string]any{"pools": list})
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
	pa, err := findPool(mm, r.PathValue("net"), r.PathValue("range"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v, err := poolView(mm, defs, pa)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("ETag", tag)
	writeJSON(w, http.StatusOK, v)
}

// poolEntity is the batch entity of a pool: not nested under the subnet's,
// so deleting a pool and then its subnet in one batch is not "touching what
// was deleted".
func poolEntity(netKey, key string) string { return "pool/" + netKey + "/" + key }

// poolView0 answers with the pool the path values name, or the key the
// operation left it with.
func poolView0(pv []string, op plannedOp) func(*model.Model) (map[string]any, error) {
	key := op.target.answer
	if key == "" && len(pv) > 1 {
		key = canonPoolKey(pv[1])
	}
	return poolResource(canonKey(pv[0]), key)
}

// poolMoved is the Location of a created pool or of one whose key changed.
func poolMoved(op plannedOp) string { return op.target.location }
