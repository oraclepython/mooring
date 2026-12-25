package api

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"uuid"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// Codes of the batch's own field errors.
const (
	codeBatchPath     = "not_allowed_in_batch"
	codeBatchMethod   = "method_not_allowed"
	codeBatchDeleted  = "targets_deleted"
	codeBatchTwice    = "set_twice"
	codeBatchUndo     = "undoes_earlier"
	codeBatchRefused  = "refused"
	codeBatchNotFound = "not_found"
	codeBatchConflict = "conflict"
	codeKeyReused     = "idempotency_key_reused"
)

// idempotencyWindow is how long an accepted batch's Idempotency-Key is
// answered with that batch's answer.
const idempotencyWindow = 24 * time.Hour

// maxBatchOps is the most operations a batch takes.
const maxBatchOps = 1000

// RegisterBatch registers POST /v1/draft/batch (§8.4): an ordered list of
// global and reservation writes applied all or nothing as one revision.
func (s *Server) RegisterBatch() {
	s.HandleFunc("POST /v1/draft/batch", s.handleBatch)
	s.HandleFunc("POST /v1/draft/batch/check", s.handleStage)
}

// batchOp is one operation of a batch: a region endpoint's method, path
// and body as it would be sent on its own.
type batchOp struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body"`
}

// opTarget is what one operation touches, for the batch refusal rules.
// Keys are relative to the operation's entity: "" is the entity itself
// (the host, or the global scope), "mac", "option/NAME", "statement/KEY" a
// field or item of it.
type opTarget struct {
	host   string // the host name in the path or POST body
	isHost bool   // a reservation operation; else the global scope or entity
	// entity is the container a non-host operation is on, "subnet/KEY";
	// "" is the global scope.
	entity  string
	fields  []string
	adds    []string // restored or set: refused after an earlier removal
	created []string // new in the batch: removing it later is an undo
	// createdID is the id a create route creates (R7-a); "" for any other route.
	createdID string
	removes   []string
	// answer is the id a block POST answers with.
	answer string
	// comment is the id a comment route answers with: its edit sets it
	// (a new or edited comment's id depends on the model).
	comment *string
}

// plannedOp is a decoded operation: its edit, change description, the
// status it answers alone and its target.
type plannedOp struct {
	edit   func(*model.Model) error
	desc   draft.ChangeDesc
	status int
	target opTarget
	// op is the effective operation stored for replay.
	op store.Op
}

func (s *Server) handleBatch(w http.ResponseWriter, r *http.Request) {
	dry := false
	switch r.URL.Query().Get("dry_run") {
	case "", "false":
	case "true":
		dry = true
	default:
		s.fail(w, r, validate.Errors{{Path: "dry_run", Code: "invalid_value", Message: "dry_run is true or false"}})
		return
	}
	req, unlock, ok := s.readBatchRequest(w, r, dry, store.OperationBatch, s.answerRepeatedBatch)
	if !ok {
		return
	}
	defer unlock()
	b := s.buildBatch(r.Context(), req.body)
	if dry {
		s.dryRunBatch(w, r, req.tag, b.headID, b.ops, b.desc, b.edit, b.results, func() *model.Model { return b.before }, b.steps, b.warn)
		return
	}
	var answer batchAnswer
	// The answer is built before anything is stored, and stored with the
	// change. The pipeline's lock is held.
	b.desc.Save = func(ctx context.Context, wr draft.Write) (store.Draft, error) {
		var err error
		if answer, err = s.batchAnswer(ctx, b, wr); err != nil {
			return store.Draft{}, err
		}
		now := time.Now()
		op := store.Operation{ID: uuid.NewV7().String(), Kind: store.OperationBatch, Status: store.OperationDone,
			Key: req.key, BodySHA256: req.bodyHash, ETag: wr.Result.ETag, Result: answer.json, CreatedAt: now}
		var ops OperationStore = s.store
		if s.opStore != nil {
			ops = s.opStore
		}
		return ops.CommitOperation(ctx, now.Add(-idempotencyWindow), wr.ExpectHead, wr.Revision, wr.Change, op)
	}
	res, ok := s.applyBatch(w, r, req.tag, b)
	if !ok {
		return
	}
	s.logFindings(answer.pre, answer.warnings)
	w.Header().Set("ETag", res.ETag)
	writeJSON(w, http.StatusOK, answer.body)
}

// batchRequest is what a request with a batch body carries.
type batchRequest struct {
	tag           string // If-Match
	body          []byte
	key, bodyHash string // "" without an Idempotency-Key
}

// readBatchRequest reads the request of a batch. With an Idempotency-Key it
// holds the key until unlock and, when an accepted request holds it already,
// answers: with repeated for one of kind with the same body, else with a
// refusal. false means the request is answered. A dry run takes no key.
func (s *Server) readBatchRequest(w http.ResponseWriter, r *http.Request, dry bool, kind string,
	repeated func(http.ResponseWriter, *http.Request, store.Operation)) (req batchRequest, unlock func(), ok bool) {
	unlock = func() {}
	var err error
	if req.tag, err = ifMatch(r); err != nil {
		s.fail(w, r, err)
		return req, unlock, false
	}
	if req.body, err = readBody(r); err != nil {
		s.fail(w, r, err)
		return req, unlock, false
	}
	if !dry {
		if req.key, err = idempotencyKey(r); err != nil {
			s.fail(w, r, err)
			return req, unlock, false
		}
	}
	if req.key == "" {
		return req, unlock, true
	}
	if unlock, err = s.keys.lock(r.Context(), req.key); err != nil {
		s.fail(w, r, err)
		return req, func() {}, false
	}
	sum := sha256.Sum256(req.body)
	req.bodyHash = hex.EncodeToString(sum[:])
	if s.answerRepeated(w, r, req, kind, repeated) {
		unlock()
		return req, func() {}, false
	}
	return req, unlock, true
}

// batch is a decoded and planned batch, ready for the pipeline.
type batch struct {
	ops     []batchOp
	steps   []stepIDs
	headID  string // the head before the pipeline, to attribute a refusal
	warn    *model.SemanticFinding
	edit    func(*model.Model) error
	desc    draft.ChangeDesc // without Save
	results []map[string]any
	// before is the head the pipeline read under its lock (for names).
	before *model.Model
}

// buildBatch decodes and plans the batch of body. A refusal is kept for the
// pipeline to return.
func (s *Server) buildBatch(ctx context.Context, body []byte) *batch {
	// A body that does not decode is refused below, through the pipeline.
	ops, perr := decodeBatch(body)
	var plan []plannedOp
	b := &batch{ops: ops}
	if perr == nil {
		plan, b.steps, perr = s.planBatch(ctx, ops)
	}
	if d, err := s.store.Draft(ctx); err == nil {
		b.headID = d.HeadID
	}
	if perr == nil {
		if b.warn, perr = s.driftGate(ctx, ops, false); perr != nil {
			plan, b.steps = nil, nil
		}
	}
	if perr != nil {
		// Through the pipeline, so If-Match is checked first.
		b.edit = func(*model.Model) error { return perr }
	} else {
		b.edit, b.desc = composeBatch(plan)
	}
	b.results = make([]map[string]any, len(plan))
	for i, p := range plan {
		b.results[i] = map[string]any{"index": i, "status": p.status, "summary": p.desc.Summary}
	}
	if b.steps != nil {
		prior, _ := perr.(*draft.Refusal) // in-batch id errors, if any
		b.desc.Prepare = func(head, base *model.Model) error {
			b.before = head
			return checkBaseIDs(b.steps, base, prior)
		}
	}
	return b
}

// batchAnswer is the answer of a batch about to be stored: the masked body,
// as a value and as JSON, and the findings to log once it is.
type batchAnswer struct {
	body          map[string]any
	json          []byte
	pre, warnings []model.SemanticFinding
}

// batchAnswer builds the answer of the write wr of b.
func (s *Server) batchAnswer(ctx context.Context, b *batch, wr draft.Write) (batchAnswer, error) {
	res := wr.Result
	res.Warnings = slices.Clone(res.Warnings)
	s.attributeFindings(ctx, wr.Before, wr.BeforeFindings, b.ops, res.Warnings)
	if b.warn != nil {
		res.Warnings = append(res.Warnings, *b.warn)
	}
	after := wr.After
	if wr.Change == nil {
		after = b.before // the head stays, with its ids
	}
	body, err := answerBody(res, after, func(after *model.Model) (map[string]any, error) {
		nameSummaries(b.results, b.before, after)
		return map[string]any{"results": b.results, "entities": batchEntities(b.steps, b.before, after)}, nil
	})
	if err != nil {
		return batchAnswer{}, err
	}
	result, err := json.Marshal(body)
	if err != nil {
		return batchAnswer{}, err
	}
	return batchAnswer{body: body, json: result, pre: res.PreExisting, warnings: res.Warnings}, nil
}

// applyBatch applies b on the head tag. false: the refusal is answered.
func (s *Server) applyBatch(w http.ResponseWriter, r *http.Request, tag string, b *batch) (draft.Result, bool) {
	res, err := s.pipeline.Apply(r.Context(), tag, b.desc, b.edit)
	if err != nil {
		s.failStore(w, r, s.attributeRefusal(r.Context(), err, b.headID, b.ops))
		return res, false
	}
	return res, true
}

// idempotencyKey is the request's Idempotency-Key, "" without one.
func idempotencyKey(r *http.Request) (string, error) {
	v := r.Header.Values("Idempotency-Key")
	if len(v) == 0 {
		return "", nil
	}
	if len(v) == 1 && len(v[0]) >= 1 && len(v[0]) <= 128 &&
		!strings.ContainsFunc(v[0], func(c rune) bool { return c < 0x21 || c > 0x7e }) {
		return v[0], nil
	}
	return "", validate.Errors{{Path: "Idempotency-Key", Code: "invalid_value", Message: "Idempotency-Key is 1 to 128 visible ASCII characters"}}
}

// answerRepeated answers a request whose key an accepted one holds: with
// repeated when that one is of kind and has the same body, else with a
// refusal. It reports whether it answered; false means the key is free.
func (s *Server) answerRepeated(w http.ResponseWriter, r *http.Request, req batchRequest, kind string,
	repeated func(http.ResponseWriter, *http.Request, store.Operation)) bool {
	op, err := s.store.OperationByKey(r.Context(), req.key, time.Now().Add(-idempotencyWindow))
	switch {
	case errors.Is(err, store.ErrNotFound):
		return false
	case err != nil:
		s.failStore(w, r, err)
	case op.BodySHA256 != req.bodyHash || op.Kind != kind:
		writeProblem(w, http.StatusUnprocessableEntity, "", validate.Errors{{Code: codeKeyReused,
			Message: "this Idempotency-Key was used for another batch; send a new key"}}, nil)
	default:
		repeated(w, r, op)
	}
	return true
}

// answerRepeatedBatch answers with the answer of the batch op.
func (s *Server) answerRepeatedBatch(w http.ResponseWriter, r *http.Request, op store.Operation) {
	var body map[string]json.RawMessage
	if err := json.Unmarshal(op.Result, &body); err != nil {
		s.fail(w, r, err)
		return
	}
	body["repeated"] = json.RawMessage("true")
	w.Header().Set("ETag", op.ETag)
	writeJSON(w, http.StatusOK, body)
}

// nameSummaries replaces the entity ids in the steps' summaries by the
// entities' names, as the pipeline does for the stored change.
func nameSummaries(results []map[string]any, before, after *model.Model) {
	for _, r := range results {
		if sum, ok := r["summary"].(string); ok {
			r["summary"] = draft.NameIDs(sum, before, after)
		}
	}
}

// decodeBatch is the operations of a batch request body.
func decodeBatch(body []byte) ([]batchOp, error) {
	var req struct {
		Operations []batchOp `json:"operations"`
	}
	if err := decodeStrict(body, &req); err != nil {
		return nil, err
	}
	return req.Operations, nil
}

// planBatch is phase one: it runs L1 and L2 on every
// operation, collecting all errors with their operation index, then applies
// the refusal rules (checkTargets). Nothing touches the model.
func (s *Server) planBatch(ctx context.Context, ops []batchOp) ([]plannedOp, []stepIDs, error) {
	if len(ops) > maxBatchOps {
		return nil, nil, validate.Errors{{Path: "operations", Code: "too_many", Message: "a batch takes at most 1000 operations"}}
	}
	if len(ops) == 0 {
		return nil, nil, validate.Errors{{Path: "operations", Code: "required", Message: "a batch needs at least one operation"}}
	}
	plan := make([]plannedOp, len(ops))
	status := 0
	var errs validate.Errors
	for i, op := range ops {
		p, err := s.planOp(op)
		if err != nil {
			st, e := indexed(i, err)
			status = max(status, st)
			errs = append(errs, e...)
			continue
		}
		plan[i] = p
	}
	if len(errs) > 0 {
		return nil, nil, &draft.Refusal{Status: status, Errors: errs}
	}
	steps := make([]stepIDs, len(plan))
	for i, p := range plan {
		steps[i] = idsOfStep(ops[i], p)
	}
	if st, errs := checkStepIDs(steps); len(errs) > 0 {
		// steps ride along: the base check (R7-c) adds its errors to these.
		return nil, steps, &draft.Refusal{Status: st, Errors: errs}
	}
	if errs := checkTargets(plan); len(errs) > 0 {
		return nil, nil, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: errs}
	}
	return plan, steps, nil
}

// batchSummary joins the steps' own summaries with "; " (ruling 10b-4).
func batchSummary(plan []plannedOp) string {
	parts := make([]string, len(plan))
	for i, p := range plan {
		parts[i] = p.desc.Summary
	}
	return strings.Join(parts, "; ")
}

// composeBatch is phase two: one edit that runs every operation's edit in
// order on the same copy, and one change description. Host renames are not
// chained here: the pipeline finds them by comparing the models by id. The
// pipeline then runs L3 and the self-check once, on the final state.
func composeBatch(plan []plannedOp) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: "/v1/draft/batch",
		Summary: batchSummary(plan)}
	for _, p := range plan {
		desc.Ops = append(desc.Ops, p.op)
	}
	return func(m *model.Model) error {
		for i, p := range plan {
			if err := p.edit(m); err != nil {
				return indexedRefusal(i, err)
			}
		}
		return nil
	}, desc
}

// indexedRefusal maps an error of operation i's edit to a refusal whose
// errors carry the index; an error that is no refusal passes through.
func indexedRefusal(i int, err error) error {
	var ref *draft.Refusal
	var errs validate.Errors
	if !errors.As(err, &ref) && !errors.As(err, &errs) {
		return err
	}
	st, e := indexed(i, err)
	out := &draft.Refusal{Status: st, Errors: e}
	if ref != nil {
		out.Findings = ref.Findings
	}
	return out
}

// indexed returns the status err maps to (as the pipeline maps an edit's
// error) and its field errors with paths prefixed by "operations[i]"; a
// refusal without field errors gets one at the operation.
func indexed(i int, err error) (int, validate.Errors) {
	pre := "operations[" + strconv.Itoa(i) + "]"
	var ref *draft.Refusal
	var errs validate.Errors
	status := http.StatusBadRequest
	switch {
	case errors.As(err, &ref):
		status, errs = ref.Status, ref.Errors
		if len(errs) == 0 {
			code := codeBatchRefused
			switch status {
			case http.StatusNotFound:
				code = codeBatchNotFound
			case http.StatusConflict:
				code = codeBatchConflict
			}
			errs = validate.Errors{{Code: code, Message: "the operation was refused"}}
		}
	case errors.As(err, &errs):
		for _, e := range errs {
			switch e.Code {
			case validate.CodeInvalidStatement, validate.CodeNotAllowed, validate.CodeWrongKind:
				status = http.StatusUnprocessableEntity
			}
		}
	default:
		return http.StatusBadRequest, validate.Errors{{Path: pre, Code: codeBatchRefused, Message: "the operation was refused"}}
	}
	out := make(validate.Errors, len(errs))
	for k, e := range errs {
		if e.Path == "" {
			e.Path = pre
		} else {
			e.Path = pre + "." + e.Path
		}
		out[k] = e
	}
	return status, out
}

// planOp routes one operation to its endpoint's entry in writeRoutes. Only
// /v1/global…, /v1/reservations… and /v1/subnets… are allowed, with the
// methods their endpoints accept; anything else is a 422.
func (s *Server) planOp(op batchOp) (plannedOp, error) {
	body := []byte(op.Body)
	if len(body) == 0 {
		body = []byte("{}")
	}
	if masked := refuseMaskedJSON(body, "body"); len(masked) > 0 {
		return plannedOp{}, masked
	}
	seg, ok := opSegments(op.Path)
	if !ok {
		return plannedOp{}, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "path", Code: codeBatchPath,
			Message: "a batch takes /v1/global, /v1/reservations, /v1/subnets, /v1/pools, /v1/shared-networks, /v1/groups, /v1/classes, /v1/subclasses, /v1/failover-peers, /v1/option-spaces, /v1/option-definitions, /v1/keys, /v1/zones, /v1/comments, /v1/blocks and /v1/profile paths only"}}}
	}
	sh := s.shapeOf(seg)
	shape := strings.Join(sh, " ")
	rt, ok := s.lookupWrite(op.Method, shape)
	if !ok {
		if s.knownShape(shape) {
			return plannedOp{}, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "method", Code: codeBatchMethod,
				Message: "the endpoint does not take this method"}}}
		}
		return plannedOp{}, &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "path", Code: codeBatchPath,
			Message: "a batch takes /v1/global, /v1/reservations, /v1/subnets, /v1/pools, /v1/shared-networks, /v1/groups, /v1/classes, /v1/subclasses, /v1/failover-peers, /v1/option-spaces, /v1/option-definitions, /v1/keys, /v1/zones, /v1/comments, /v1/blocks and /v1/profile write paths only"}}}
	}
	var pv []string
	for i, x := range sh {
		if x == "*" {
			pv = append(pv, seg[i])
		}
	}
	// prevOp "": the op the option has at this point of the batch is not
	// known before the edits run, so the summary never words an op change.
	p, err := rt.plan(pv, body, "")
	p.status = cmp.Or(rt.status, http.StatusOK)
	if err != nil {
		return plannedOp{}, err
	}
	eb, err := effectiveBody(op.Body, p.target.createdID)
	if err != nil {
		return plannedOp{}, err
	}
	p.op = store.Op{Method: op.Method, Path: op.Path, Body: eb}
	if seg[0] == "subnets" && len(seg) > 1 && p.target.entity == "" {
		p.target.entity = "subnet/" + seg[1]
	}
	if seg[0] == "pools" && len(seg) > 1 && p.target.entity == "" {
		p.target.entity = "pool/" + seg[1]
	}
	if seg[0] == "reservations" {
		p.target.isHost = true
		if len(seg) > 1 {
			p.target.host = seg[1]
		}
	}
	return p, nil
}

func globalStatementAny(t string) (any, error) { return parseGlobalStatement("", t) }
func hostStatementAny(t string) (any, error)   { return parseHostStatement("", t) }

// opSegments splits an operation path below /v1 into unescaped segments; ok
// is false for a path outside /v1/global, /v1/reservations, /v1/subnets, /v1/pools,
// /v1/shared-networks, /v1/groups, /v1/classes, /v1/subclasses, /v1/failover-peers
// and the other batch prefixes (the accepted list is in the check below), or
// with a query or an empty segment. The segment after a family is the
// entity's id.
func opSegments(p string) ([]string, bool) {
	u, err := url.Parse(p)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "" || u.Host != "" {
		return nil, false
	}
	raw, ok := strings.CutPrefix(u.EscapedPath(), "/v1/")
	if !ok {
		return nil, false
	}
	parts := strings.Split(raw, "/")
	if parts[0] != "global" && parts[0] != "reservations" && parts[0] != "subnets" && parts[0] != "pools" && parts[0] != "shared-networks" && parts[0] != "groups" && parts[0] != "classes" && parts[0] != "subclasses" && parts[0] != "failover-peers" && parts[0] != "option-spaces" && parts[0] != "option-definitions" &&
		parts[0] != "keys" && parts[0] != "zones" && parts[0] != "comments" && parts[0] != "blocks" && parts[0] != "profile" {
		return nil, false
	}
	for i, s := range parts {
		v, err := url.PathUnescape(s)
		if err != nil || v == "" {
			return nil, false
		}
		parts[i] = v
	}
	return parts, true
}

// shapeOf is the batch path shape of seg. A profile path takes the shape of
// the profile write whose pattern it matches (the variable segments are the
// pattern's); any other path's is routeShape's.
func (s *Server) shapeOf(seg []string) []string {
	if seg[0] != "profile" {
		return routeShape(seg)
	}
	for _, rt := range s.writes {
		ps := strings.Split(strings.TrimPrefix(rt.pattern, "/v1/"), "/")
		if ps[0] != "profile" || len(ps) != len(seg) {
			continue
		}
		match := true
		for i, p := range ps {
			if !strings.HasPrefix(p, "{") && p != seg[i] {
				match = false
			}
		}
		if match {
			return strings.Split(rt.shape(), " ")
		}
	}
	return seg
}

// routeShape replaces the variable segments (host and option names) by "*".
func routeShape(seg []string) []string {
	out := slices.Clone(seg)
	for i := range out {
		if i > 0 && (out[i-1] == "reservations" || out[i-1] == "subnets" || out[i-1] == "shared-networks" || out[i-1] == "groups" || out[i-1] == "classes" || out[i-1] == "failover-peers" || out[i-1] == "subclasses" || out[i-1] == "option-spaces" || out[i-1] == "option-definitions" || out[i-1] == "keys" || out[i-1] == "zones" || out[i-1] == "comments" || out[i-1] == "pools" || out[i-1] == "options" || out[i-1] == "blocks") {
			out[i] = "*"
		}
	}
	return out
}

func one(k string) []string { return []string{k} }

// optionKey is the target key of an option name.
func optionKey(name string) string { return "option/" + strings.TrimPrefix(name, "dhcp.") }

// present returns the keys of the JSON fields of body that names maps.
func present(body []byte, names map[string]string) []string {
	var m map[string]json.RawMessage
	_ = json.Unmarshal(body, &m)
	var out []string
	for f, k := range names {
		if _, ok := m[f]; ok {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return out
}

// statementTarget is the target of a statement POST or DELETE (del): the
// statement's identity (itemKey), plus the replaced one's for a POST with
// replace. A plain POST adds, a DELETE removes; a replace only sets.
func statementTarget(body []byte, parse func(string) (any, error), del bool) opTarget {
	var req statementRequest
	_ = json.Unmarshal(body, &req)
	if text, err := statementSource("statement", req.Statement, req.Name, req.Value); err == nil {
		req.Statement = text
	}
	key := func(text string) string {
		st, err := parse(text)
		if err != nil || itemKey(st) == "" {
			return "statement/x:" + text
		}
		return "statement/" + itemKey(st)
	}
	k := key(req.Statement)
	t := opTarget{fields: one(k)}
	switch {
	case del:
		t.removes = one(k)
	case req.Replace != "":
		if o := key(req.Replace); o != k {
			t.fields = append(t.fields, o)
		}
	default:
		t.adds, t.created = one(k), one(k)
	}
	return t
}

// checkTargets applies the batch refusal rules (§8.4, dhcpres §7.3) to the
// planned operations, in order. Entities are the global scope's options and
// statements (by identity) and hosts (by id: a rename is a plain field
// change and keeps the id); fields are a PATCH's JSON fields and the option
// or statement identities of PUT, POST and DELETE, a whole-list field
// covering each item of it. An operation is refused when it
//   - restores what an earlier one removed, or removes what an earlier one
//     created (a PUT may replace, so a PUT then DELETE is a set twice) (undo);
//   - touches an entity or item an earlier one deleted, or one inside it
//     (a sibling in the same scope is not touched: D5);
//   - sets a field (or item) an earlier one set.
//
// Each error names the operation and the earlier one it conflicts with.
func checkTargets(plan []plannedOp) validate.Errors {
	type done struct{ fields, adds, created, removes []string }
	var hist []done
	var errs validate.Errors
	for i, p := range plan {
		scope := "global"
		switch {
		case p.target.isHost:
			scope = "host/" + p.target.host
		case p.target.entity != "":
			scope = p.target.entity
		}
		abs := func(ks []string) []string {
			out := make([]string, len(ks))
			for k, r := range ks {
				out[k] = scope
				if r != "" {
					out[k] += "/" + r
				}
			}
			return out
		}
		cur := done{abs(p.target.fields), abs(p.target.adds), abs(p.target.created), abs(p.target.removes)}
		// What the operation touches: its fields and, for a host, the host.
		touches := cur.fields
		if p.target.isHost || p.target.entity != "" {
			touches = append(slices.Clone(touches), scope)
		}
		code, j := "", -1
		for jj, h := range hist {
			switch {
			case overlaps(cur.adds, h.removes) || overlaps(cur.removes, h.created):
				code, j = codeBatchUndo, jj
			case within(touches, h.removes):
				code, j = codeBatchDeleted, jj
			case overlaps(cur.fields, h.fields):
				code, j = codeBatchTwice, jj
			default:
				continue
			}
			break
		}
		if code != "" {
			errs = append(errs, batchConflict(i, j, code)...)
		}
		hist = append(hist, cur)
	}
	return errs
}

// batchConflict is the pair of field errors for operation i conflicting
// with the earlier operation j.
func batchConflict(i, j int, code string) validate.Errors {
	msg := map[string]string{
		codeBatchUndo:    "the operation undoes an earlier operation of the batch",
		codeBatchDeleted: "the operation targets what an earlier operation of the batch deleted",
		codeBatchTwice:   "the operation sets what an earlier operation of the batch set",
	}[code]
	return validate.Errors{
		{Path: "operations[" + strconv.Itoa(i) + "]", Code: code, Message: msg},
		{Path: "operations[" + strconv.Itoa(j) + "]", Code: code, Message: "the earlier operation it conflicts with"},
	}
}

// within reports whether a key of a equals a key of b or lies inside it
// ("host/a/mac" lies inside "host/a"; "host/a" does not lie inside
// "host/a/mac").
func within(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || strings.HasPrefix(x, y+"/") {
				return true
			}
		}
	}
	return false
}

// overlaps reports whether a key of a equals a key of b or one contains the
// other ("host/a" contains "host/a/mac").
func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x == y || strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/") {
				return true
			}
		}
	}
	return false
}

// dryRunBatch answers POST /v1/draft/batch?dry_run=true: the batch's checks,
// the effects and findings it would give, the masked diff from the draft's
// base to the would-be head, and a dhcpd -t run on that head's rendering
// when a helper is there. Nothing is stored and no deployment is recorded.
func (s *Server) dryRunBatch(w http.ResponseWriter, r *http.Request, tag, headID string, ops []batchOp, desc draft.ChangeDesc, edit func(*model.Model) error, results []map[string]any, beforeHead func() *model.Model, steps []stepIDs, warn *model.SemanticFinding) {
	res, err := s.pipeline.Preview(r.Context(), tag, desc, edit)
	if err != nil {
		err = s.attributeRefusal(r.Context(), err, headID, ops)
		s.failStore(w, r, err)
		return
	}
	res.Warnings = slices.Clone(res.Warnings)
	s.attributeAt(r.Context(), headID, ops, res.Warnings)
	if warn != nil {
		res.Warnings = append(res.Warnings, *warn)
	}
	base, _, err := s.pipeline.Revision(r.Context(), res.Draft.BaseID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	before := beforeHead() // set by the Prepare hook, under the lock
	nameSummaries(results, before, res.Head)
	diff, err := s.diffView(r.Context(), base, res.Head)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	test, err := s.dryRunTest(r.Context(), res.Head)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ev := []effectView{}
	for _, e := range res.Effects {
		ev = append(ev, newEffectView(e))
	}
	s.logFindings(res.PreExisting, res.Warnings)
	w.Header().Set("ETag", res.ETag)
	writeJSON(w, http.StatusOK, map[string]any{
		"dry_run":      true,
		"etag":         res.ETag,
		"changed":      !res.NoChange,
		"results":      results,
		"entities":     batchEntities(steps, before, res.Head),
		"effects":      ev,
		"warnings":     findingViews(res.Warnings),
		"pre_existing": findingViews(res.PreExisting),
		"diff":         diff,
		"test":         test,
	})
}

// dryRunTest is the "test" object of a dry run: dhcpd -t on head's rendering
// through the helper, or why it did not run. Only a render failure is an
// error; no outcome of the helper is a problem document.
func (s *Server) dryRunTest(ctx context.Context, head *model.Model) (map[string]any, error) {
	d, err := s.deployer()
	if err != nil {
		return map[string]any{"ran": false, "reason": "no_helper"}, nil
	}
	if s.pipeline.Deploying() {
		return map[string]any{"ran": false, "reason": "deployment_running"}, nil
	}
	out, err := render.SelfCheck(head)
	if err != nil {
		return nil, err
	}
	res, err := d.Validate(ctx, out)
	var de *deploy.Error
	switch {
	case err == nil:
		return map[string]any{"ran": true, "ok": true, "problems": []string{}}, nil
	case errors.As(err, &de) && errors.Is(err, deploy.ErrTestFailed):
		return map[string]any{"ran": true, "ok": false, "problems": maskLines(res.Problems)}, nil
	case errors.As(err, &de) && errors.Is(err, deploy.ErrFiles):
		return map[string]any{"ran": false, "reason": "files_failed"}, nil
	case errors.As(err, &de):
		return map[string]any{"ran": false, "reason": "helper_failed"}, nil
	default:
		return nil, err
	}
}
