package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// Batch checks by id (leg 13b, rulings R7-a to R7-d): each step's ids are
// read from its path and body without a model lookup.

const (
	codeCreatedLater = "created_later"
	codeIDTaken      = "id_taken"
)

// stepIDs are the ids one batch step touches: the entity of its own path
// (own; the created id for a create), the id it creates, and every other
// well-formed entity id in its path or body, in document order (used).
type stepIDs struct {
	own     string
	created string
	used    []string
	deletes bool // a DELETE on the entity's own path
}

// idsOfStep is the stepIDs of op, planned as p. The segments are the
// operation path's below /v1.
func idsOfStep(op batchOp, p plannedOp) stepIDs {
	var s stepIDs
	s.created = p.target.createdID
	seg, _ := opSegments(op.Path)
	if len(seg) > 1 {
		if _, ok := model.ParseID(seg[1]); ok {
			s.own = seg[1]
			s.deletes = op.Method == http.MethodDelete && len(seg) == 2
		}
	}
	if s.created != "" {
		s.own = s.created
	}
	add := func(id string) {
		if id == s.created {
			return
		}
		for _, u := range s.used {
			if u == id {
				return
			}
		}
		s.used = append(s.used, id)
	}
	if s.own != "" && s.own != s.created {
		add(s.own)
	}
	dec := json.NewDecoder(bytes.NewReader(op.Body))
	refIDs(dec, "", add)
	return s
}

// referenceFields are the body keys whose string value a handler resolves as
// an entity id, at any depth: parent (every entity's group), subnet (host,
// pool), members_of and permits' class refs (pool permits), failover_peer
// (pool), key (pool, zone, option-def keys), class (subclass). A comment's
// anchor is read apart (anchorIDs). Text-like fields (text, value,
// statements, other, data, names) never count.
var referenceFields = map[string]bool{
	"parent": true, "subnet": true, "members_of": true,
	"failover_peer": true, "key": true, "class": true,
}

// refIDs reads the next JSON value from dec and calls add, in document
// order, for each entity id held by a reference field (key names the field
// the value belongs to; "" for the root and for array items of an unnamed
// parent, which inherit their array's key).
func refIDs(dec *json.Decoder, key string, add func(string)) {
	tok, err := dec.Token()
	if err != nil {
		return
	}
	switch v := tok.(type) {
	case string:
		if referenceFields[key] {
			if _, ok := model.ParseID(v); ok {
				add(v)
			}
		} else if key == "anchor" {
			for _, id := range anchorIDs(v) {
				add(id)
			}
		}
	case json.Delim:
		switch v {
		case '{':
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return
				}
				k, _ := kt.(string)
				refIDs(dec, k, add)
			}
		case '[':
			for dec.More() {
				refIDs(dec, key, add)
			}
		}
		_, _ = dec.Token() // the closing delimiter
	}
}

// anchorIDs are the entity ids a comment anchor names: after an optional
// "option:" the leading "/"-separated segments that are ids, e.g.
// option:<id>/routers, <id>/else, <id>/fixed-address.
func anchorIDs(anchor string) []string {
	var out []string
	for _, seg := range strings.Split(strings.TrimPrefix(anchor, "option:"), "/") {
		if _, ok := model.ParseID(seg); !ok {
			break
		}
		out = append(out, seg)
	}
	return out
}

// checkStepIDs applies R7-b: a second create of an id an earlier step
// creates is id_taken, a used id a later step creates is created_later. The
// status is 409 when any error is an id_taken, else 422. R7-c (the base) is
// checked under the pipeline lock, by checkBaseIDs.
func checkStepIDs(steps []stepIDs) (int, validate.Errors) {
	first := map[string]int{}
	for i, s := range steps {
		if s.created == "" {
			continue
		}
		if _, ok := first[s.created]; !ok {
			first[s.created] = i
		}
	}
	var errs validate.Errors
	status := http.StatusUnprocessableEntity
	at := func(i int) string { return "operations[" + strconv.Itoa(i) + "]" }
	for i, s := range steps {
		if s.created != "" {
			if j := first[s.created]; j < i {
				errs = append(errs, validate.FieldError{Path: at(i), Code: codeIDTaken, Message: "this id is created at step " + strconv.Itoa(j)})
				status = http.StatusConflict
				continue
			}
		}
		for _, u := range s.used {
			if k, ok := first[u]; ok && k > i {
				errs = append(errs, validate.FieldError{Path: at(i), Code: codeCreatedLater, Message: u + " is created at step " + strconv.Itoa(k) + "; move this step after it"})
				break
			}
		}
	}
	return status, errs
}

// checkBaseIDs applies R7-c on the draft's base model, as the Prepare hook of
// the pipeline: a create of an id the base holds is a 409 id_taken at its
// step. prior, the in-batch id refusal of checkStepIDs if there was one, is
// merged in, errors in step order; with no base error the hook returns nil
// (the edit then returns prior itself).
func checkBaseIDs(steps []stepIDs, base *model.Model, prior *draft.Refusal) error {
	var errs validate.Errors
	for i, s := range steps {
		if s.created != "" && model.IDTaken(base, s.created) {
			errs = append(errs, validate.FieldError{Path: "operations[" + strconv.Itoa(i) + "]", Code: codeIDTaken, Message: "an entity of the base revision already has this id"})
		}
	}
	if len(errs) == 0 {
		return nil
	}
	if prior == nil {
		return &draft.Refusal{Status: http.StatusConflict, Errors: errs}
	}
	// Each step has at most one in-batch error and one base error, the
	// in-batch one first.
	step := func(e validate.FieldError) int {
		n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(e.Path, "operations["), "]"))
		return n
	}
	all := append(slices.Clone(prior.Errors), errs...)
	slices.SortStableFunc(all, func(a, b validate.FieldError) int { return step(a) - step(b) })
	return &draft.Refusal{Status: http.StatusConflict, Errors: all}
}

// entityView is one entry of the "entities" of a batch answer.
type entityView struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name,omitempty"`
	Steps     []int  `json:"steps"`
	CreatedAt *int   `json:"created_at,omitempty"`
	DeletedAt *int   `json:"deleted_at,omitempty"`
}

// batchEntities is the "entities" list (R7-d): one entry per id a step
// creates or uses, in order of first appearance. Names come from the model
// after the batch, else before it.
func batchEntities(steps []stepIDs, before, after *model.Model) []entityView {
	out := []entityView{}
	idx := map[string]int{}
	touch := func(id string, i int) *entityView {
		n, ok := idx[id]
		if !ok {
			k, _ := model.ParseID(id)
			v := entityView{ID: id, Kind: string(k), Steps: []int{}}
			for _, m := range []*model.Model{after, before} {
				if m == nil || v.Name != "" {
					continue
				}
				if name, ok := model.NameByID(m, id); ok {
					v.Name = name
				}
			}
			idx[id] = len(out)
			out = append(out, v)
			n = idx[id]
		}
		e := &out[n]
		if len(e.Steps) == 0 || e.Steps[len(e.Steps)-1] != i {
			e.Steps = append(e.Steps, i)
		}
		return e
	}
	for i, s := range steps {
		if s.own != "" {
			e := touch(s.own, i)
			if s.created != "" && e.CreatedAt == nil {
				e.CreatedAt = new(i)
			}
			if s.deletes {
				e.DeletedAt = new(i)
			}
		}
		for _, u := range s.used {
			touch(u, i)
		}
	}
	return out
}
