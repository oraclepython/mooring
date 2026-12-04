package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/validate"
)

// Entity ids in the API (leg 13b): every entity is addressed by its id,
// "<kind>=<uuid>". entityByID is the path-id check the id routes share;
// POST /v1/ids hands out a new id of a kind, so a client can name an entity
// before it creates it.

// badRequest is a 400 refusal with one field error.
func badRequest(path, code, msg string) error {
	return &draft.Refusal{Status: http.StatusBadRequest, Errors: validate.Errors{{Path: path, Code: code, Message: msg}}}
}

// checkID is the pure part of entityByID: a 400 invalid_id when id is not
// an entity id, 400 wrong_kind when its kind is not one of want. path is
// the error path: "" for a path id, the field's name for a body field (whose
// message then says "field").
func checkID(path, id string, want ...model.Kind) error {
	k, ok := model.ParseID(id)
	if !ok {
		return badRequest(path, "invalid_id", "not an entity id: <kind>=<lower-case uuid>")
	}
	if len(want) > 0 {
		match := false
		names := make([]string, len(want))
		for i, w := range want {
			match = match || w == k
			names[i] = string(w)
		}
		if !match {
			what := "path"
			if path != "" {
				what = "field"
			}
			return badRequest(path, "wrong_kind", "this "+what+" takes a "+strings.Join(names, " or ")+" id, not a "+string(k)+" id")
		}
	}
	return nil
}

// entityByID returns the entity of m with the given id: a 400 invalid_id
// when id is not an entity id, 400 wrong_kind when its kind is not one of
// want, 404 when no entity has it.
func entityByID(m *model.Model, id string, want ...model.Kind) (any, error) {
	if err := checkID("", id, want...); err != nil {
		return nil, err
	}
	it, _, found := model.FindByID(m, id)
	if !found {
		return nil, notFound()
	}
	return it, nil
}

// createID is the id of a create: a new one of kind k when the body sent
// none (raw is nil), else the one it sent, checked.
func createID(raw json.RawMessage, k model.Kind) (string, error) {
	if raw == nil {
		return model.NewID(k), nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", badRequest("id", "invalid_id", "id must be a string: <kind>=<lower-case uuid>")
	}
	if err := checkID("id", s, k); err != nil {
		return "", err
	}
	return s, nil
}

// idTaken is the 409 for a create whose id an entity already has.
func idTaken() error {
	return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "id", Code: "id_taken", Message: "an entity already has this id"}}}
}

// handleNewID is POST /v1/ids: a new id of the kind in the body. It changes
// nothing: no draft, no If-Match.
func (s *Server) handleNewID(w http.ResponseWriter, r *http.Request) {
	body, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var req struct {
		Kind *string `json:"kind"`
	}
	if err := decodeStrict(body, &req); err != nil {
		s.fail(w, r, err)
		return
	}
	names := make([]string, len(model.Kinds))
	for i, k := range model.Kinds {
		names[i] = string(k)
		if req.Kind != nil && *req.Kind == string(k) {
			writeJSON(w, http.StatusOK, map[string]string{"id": model.NewID(k)})
			return
		}
	}
	s.fail(w, r, badRequest("kind", "invalid_kind", "kind must be one of: "+strings.Join(names, ", ")))
}

// filterByName keeps the items of a list whose field is exactly the "name"
// query parameter, when the request has one.
func filterByName(r *http.Request, list []map[string]any, field string) []map[string]any {
	if !r.URL.Query().Has("name") {
		return list
	}
	want := r.URL.Query().Get("name")
	out := []map[string]any{}
	for _, v := range list {
		if v[field] == want {
			out = append(out, v)
		}
	}
	return out
}

// idFindingViews is the id_findings of an answer: the code, the entity's id
// when it has one and the line of the marker or block (none for a marker drift finds missing from a file without any); never comment text.
func idFindingViews(fs []model.IDFinding) []map[string]any {
	out := []map[string]any{}
	for _, f := range fs {
		v := map[string]any{"code": f.Code}
		if f.Pos.Line > 0 {
			v["line"] = f.Pos.Line
		}
		if f.ID != "" {
			v["id"] = f.ID
		}
		out = append(out, v)
	}
	return out
}
