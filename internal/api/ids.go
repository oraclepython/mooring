package api

import (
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

// entityByID returns the entity of m with the given id: a 400 invalid_id
// when id is not an entity id, 400 wrong_kind when its kind is not one of
// want, 404 when no entity has it.
func entityByID(m *model.Model, id string, want ...model.Kind) (any, error) {
	k, ok := model.ParseID(id)
	if !ok {
		return nil, badRequest("", "invalid_id", "not an entity id: <kind>=<lower-case uuid>")
	}
	if len(want) > 0 {
		match := false
		names := make([]string, len(want))
		for i, w := range want {
			match = match || w == k
			names[i] = string(w)
		}
		if !match {
			return nil, badRequest("", "wrong_kind", "this path takes a "+strings.Join(names, " or ")+" id, not a "+string(k)+" id")
		}
	}
	it, _, found := model.FindByID(m, id)
	if !found {
		return nil, notFound()
	}
	return it, nil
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
