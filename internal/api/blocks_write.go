package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// blockPost is the edit of POST …/blocks: a new if or switch at the end of
// the scope's body (after its last block of the same kind) or, nested
// (parent is the ID of a block), at the end of the parent's branch named
// by the request's branch ("" the if's body; "elsif/N", "else",
// "cases/N", "default"). The block's ID is the one sent (409 when a block
// has it), else one drawn when the request is planned.
func blockPost(body []byte, path, parent string, region func(*model.Model) (any, error)) (plannedOp, error) {
	req, els, def, err := parseBlock(body, true, parent != "")
	if err != nil {
		return plannedOp{}, err
	}
	var id string
	if req.ID != nil {
		_ = json.Unmarshal(req.ID, &id)
	}
	sent := id != ""
	if !sent {
		id = model.NewBlockID(model.Kind(*req.Kind), nil)
	}
	branch := ""
	if req.Branch != nil {
		branch = *req.Branch
	}
	sum := "add " + *req.Kind + " block " + id + " in " + strings.TrimPrefix(path, "/v1/")
	if branch != "" {
		sum += "/" + branch
	}
	desc := draft.ChangeDesc{Method: http.MethodPost, Path: path + "/blocks", Summary: sum}
	place := func(m *model.Model) error {
		for _, b := range model.Blocks(m) {
			if model.BlockID(b.Block) == id {
				if sent {
					return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "id", Code: "exists", Message: "a block with this id is already declared"}}}
				}
				return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Code: "id_collision", Message: "the drawn block id is in use; send the request again"}}}
			}
		}
		var b any
		switch *req.Kind {
		case "switch":
			b = &model.Switch{ID: id, Body: []model.SwitchItem{}}
		case "on":
			b = &model.On{ID: id, Body: []model.ExecItem{}}
		case "define":
			b = &model.Define{ID: id, Params: []string{}, Body: []model.ExecItem{}}
		default:
			b = &model.If{ID: id, Body: []model.ExecItem{}}
		}
		if region != nil {
			r, err := region(m)
			if err != nil {
				return err
			}
			bd, err := newBuilder(m, nil, r)
			if err != nil {
				return err
			}
			if err := bd.apply(m, b, req, els, def, true); err != nil {
				return err
			}
			return placeIn(r, b)
		}
		pb, err := findBlock(m, parent)
		if err != nil {
			return err
		}
		if req.BranchText != nil {
			if err := checkBranchText(m, parent, branch, *req.BranchText); err != nil {
				return err
			}
		}
		bd, err := newBuilder(m, nil, pb)
		if err != nil {
			return err
		}
		if err := bd.apply(m, b, req, els, def, true); err != nil {
			return err
		}
		return placeInBranch(pb, branch, b.(model.ExecItem))
	}
	edit := func(m *model.Model) error {
		before := unboundReads(m)
		if err := place(m); err != nil {
			return err
		}
		b, err := findBlock(m, id)
		if err != nil {
			return err
		}
		return unboundRefusal(m, b, before, req.Params != nil)
	}
	return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "block/" + id, fields: one(""), adds: one(""), created: one(""), answer: id}}, nil
}

// branchRefusal is the 422 for a branch the block does not have.
func branchRefusal() error {
	return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: validate.Errors{{Path: "branch", Code: "unknown_branch",
		Message: `branch must name a branch of the block: "" (an if's body), "elsif/N", "else", "cases/N" or "default"`}}}
}

// checkBranchText refuses a create whose branch br of block id has another
// text than want, the one a GET showed: the branches changed since the read.
// A branch the block does not have is left to placeInBranch.
func checkBranchText(m *model.Model, id, br, want string) error {
	// The view reads the masked copy, so compare with that.
	bv, err := newBlockViewer(m)
	if err != nil {
		return err
	}
	b, err := findBlock(bv.mm, id)
	if err != nil {
		return err
	}
	if have, ok := branchText(b, br); ok && have != want {
		return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "branch_text", Code: "branch_changed",
			Message: "the branch at this position is not the one named by branch_text; read the block again"}}}
	}
	return nil
}

// placeInBranch appends it to the body of branch br of block b.
func placeInBranch(b any, br string, it model.ExecItem) error {
	kind, n := br, -1
	if k, num, ok := strings.Cut(br, "/"); ok {
		v, err := strconv.Atoi(num)
		if err != nil || v < 0 || strconv.Itoa(v) != num {
			return branchRefusal()
		}
		kind, n = k, v
	}
	switch x := b.(type) {
	case *model.On:
		if kind == "" && n < 0 {
			x.Body = append(x.Body, it)
			return nil
		}
	case *model.Define:
		if kind == "" && n < 0 {
			x.Body = append(x.Body, it)
			return nil
		}
	case *model.If:
		switch {
		case kind == "" && n < 0:
			x.Body = append(x.Body, it)
		case kind == "elsif" && n >= 0 && n < len(x.Elsifs):
			x.Elsifs[n].Body = append(x.Elsifs[n].Body, it)
		case kind == "else" && n < 0 && x.Else != nil:
			x.Else.Body = append(x.Else.Body, it)
		default:
			return branchRefusal()
		}
		return nil
	case *model.Switch:
		pre, arms := splitSwitch(x.Body)
		cases := 0
		for i, a := range arms {
			_, isCase := a.label.(*model.Case)
			hit := isCase && kind == "cases" && cases == n || !isCase && kind == "default" && n < 0
			if isCase {
				cases++
			}
			if hit {
				arms[i].body = append(arms[i].body, it.(model.SwitchItem))
				x.Body = joinSwitch(pre, arms)
				return nil
			}
		}
	}
	return branchRefusal()
}

// blockPatch is the edit of PATCH /v1/blocks/{id}.
func blockPatch(id string, body []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
	req, els, def, err := parseBlock(body, false, false)
	if err != nil {
		return nil, draft.ChangeDesc{}, err
	}
	desc := draft.ChangeDesc{Method: http.MethodPatch, Path: blockPath(id), Summary: "edit block " + id}
	return func(m *model.Model) error {
		before := unboundReads(m)
		b, err := findBlock(m, id)
		if err != nil {
			return err
		}
		if _, ok := b.(*model.Switch); ok && req.Body != nil {
			return &draft.Refusal{Status: http.StatusBadRequest, Errors: validate.Errors{switchBodyError()}}
		}
		if errs := foreignFields(blockKind(b), req); len(errs) > 0 {
			return &draft.Refusal{Status: http.StatusUnprocessableEntity, Errors: errs}
		}
		bd, err := newBuilder(m, b, b)
		if err != nil {
			return err
		}
		if err := bd.apply(m, b, req, els, def, false); err != nil {
			return err
		}
		return unboundRefusal(m, b, before, req.Params != nil)
	}, desc, nil
}

// blockDelete is the edit of DELETE /v1/blocks/{id}: the block goes with
// everything in it; a define called outside itself stays (409).
func blockDelete(id string) (func(*model.Model) error, draft.ChangeDesc) {
	desc := draft.ChangeDesc{Method: http.MethodDelete, Path: blockPath(id), Summary: "delete block " + id}
	return func(m *model.Model) error {
		b, err := findBlock(m, id)
		if err != nil {
			return err
		}
		for _, x := range model.Blocks(m) {
			if d, ok := x.Block.(*model.Define); ok && (d == b || blockHolds(b, d)) {
				if err := calledRefusal(m, b, d, "deleted"); err != nil {
					return err
				}
			}
		}
		r := model.ParentOf(m, b)
		body := bodyOf(r)
		for i := range body.Len() {
			if body.Index(i).Interface() == b {
				removeAt(body, i)
				return nil
			}
		}
		return notFound()
	}, desc
}
