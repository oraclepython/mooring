package ns10

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/profile"
	"github.com/oraclepython/mooring/internal/validate"
)

const msgRange = "range must be <first>-<last> (IPv4)"

func refusal(status int, path, code, msg string) error {
	return &draft.Refusal{Status: status, Errors: validate.Errors{{Path: path, Code: code, Message: msg}}}
}

// subnetID checks that a path value is a subnet id: a 400 invalid_id when it
// is not an entity id, a 400 wrong_kind for an id of another kind.
func subnetID(id string) error {
	k, ok := model.ParseID(id)
	switch {
	case !ok:
		return refusal(http.StatusBadRequest, "", "invalid_id", msgID)
	case k != model.KindSubnet:
		return refusal(http.StatusBadRequest, "", "wrong_kind", "this path takes a subnet id, not a "+string(k)+" id")
	}
	return nil
}

const msgID = "not an entity id: <kind>=<lower-case uuid>"

// entryBody is the answer for the entry under id: the subnet's label is
// there when a subnet has the id (an orphan entry has none).
func entryBody(m *model.Model, id string, rs Ranges) map[string]any {
	b := map[string]any{"subnet": id}
	if l, ok := model.NameByID(m, id); ok {
		b["subnet_label"] = l
	}
	if rs.Static != nil {
		b["static_range"] = rs.Static.String()
	}
	if rs.Reservation != nil {
		b["reservation_range"] = rs.Reservation.String()
	}
	return b
}

func (nsProfile) Reads() []profile.Read {
	return []profile.Read{
		{Pattern: "/v1/profile/subnets", View: func(_ []string, m *model.Model) (map[string]any, int, error) {
			d, err := Decode(m)
			if err != nil {
				return nil, 0, err
			}
			subnets := map[string]any{}
			for k, rs := range d.Subnets {
				e := entryBody(m, k, rs)
				delete(e, "subnet")
				subnets[k] = e
			}
			return map[string]any{"subnets": subnets}, http.StatusOK, nil
		}},
		{Pattern: "/v1/profile/subnets/{id}", View: func(pv []string, m *model.Model) (map[string]any, int, error) {
			if err := subnetID(pv[0]); err != nil {
				var r *draft.Refusal
				errors.As(err, &r)
				e := r.Errors[0]
				return map[string]any{"code": e.Code, "message": e.Message}, http.StatusBadRequest, nil
			}
			d, err := Decode(m)
			if err != nil {
				return nil, 0, err
			}
			rs, ok := d.Subnets[pv[0]]
			if !ok {
				return map[string]any{"message": "no ranges for this subnet"}, http.StatusNotFound, nil
			}
			return entryBody(m, pv[0], rs), http.StatusOK, nil
		}},
	}
}

func entity(id string) string { return "profile/ns10/subnet/" + id }

// view answers a write with the entry as it now is.
func view(id string) func([]string, *model.Model) (map[string]any, error) {
	return func(_ []string, m *model.Model) (map[string]any, error) {
		d, err := Decode(m)
		if err != nil {
			return nil, err
		}
		return entryBody(m, id, d.Subnets[id]), nil
	}
}

func parseOpt(s *string, path string) (*Range, error) {
	if s == nil {
		return nil, nil
	}
	r, err := ParseRange(*s)
	if err != nil {
		return nil, validate.Errors{{Path: path, Code: "invalid_range", Message: msgRange}}
	}
	return &r, nil
}

func (nsProfile) Writes() []profile.Write {
	const pat = "/v1/profile/subnets/{id}"
	return []profile.Write{
		{Method: http.MethodPut, Pattern: pat,
			Plan: func(pv []string, body []byte) (func(*model.Model) error, string, profile.Target, error) {
				key := pv[0]
				if err := subnetID(key); err != nil {
					return nil, "", profile.Target{}, err
				}
				var in struct {
					Static      *string `json:"static_range"`
					Reservation *string `json:"reservation_range"`
				}
				dec := json.NewDecoder(strings.NewReader(string(body)))
				dec.DisallowUnknownFields()
				if err := dec.Decode(&in); err != nil {
					return nil, "", profile.Target{}, validate.Errors{{Path: "body", Code: "invalid_body", Message: "request body is not valid"}}
				}
				st, err := parseOpt(in.Static, "static_range")
				if err != nil {
					return nil, "", profile.Target{}, err
				}
				rv, err := parseOpt(in.Reservation, "reservation_range")
				if err != nil {
					return nil, "", profile.Target{}, err
				}
				edit := func(m *model.Model) error {
					subnets, _, _, _ := semantic.Places(m)
					if !slices.ContainsFunc(subnets, func(s semantic.SubnetPlace) bool { return s.Subnet.ID == key }) {
						return refusal(http.StatusNotFound, "", "not_found", "no subnet has this id")
					}
					d, err := Decode(m)
					if err != nil {
						return err
					}
					d.Subnets = maps.Clone(d.Subnets)
					if d.Subnets == nil {
						d.Subnets = map[string]Ranges{}
					}
					d.Conflicts = maps.Clone(d.Conflicts)
					delete(d.Conflicts, key)
					if st == nil && rv == nil {
						delete(d.Subnets, key)
					} else {
						d.Subnets[key] = Ranges{Static: st, Reservation: rv}
					}
					return Encode(m, d)
				}
				return edit, "set ranges of subnet " + key, profile.Target{Entity: entity(key), Adds: []string{"ranges"}}, nil
			},
			View: func(pv []string, m *model.Model) (map[string]any, error) { return view(pv[0])(pv, m) },
		},
		{Method: http.MethodDelete, Pattern: pat,
			Plan: func(pv []string, _ []byte) (func(*model.Model) error, string, profile.Target, error) {
				key := pv[0]
				if err := subnetID(key); err != nil {
					return nil, "", profile.Target{}, err
				}
				edit := func(m *model.Model) error {
					d, err := Decode(m)
					if err != nil {
						return err
					}
					if _, ok := d.Subnets[key]; !ok {
						return refusal(http.StatusNotFound, "", "not_found", "no ranges for this subnet")
					}
					d.Subnets = maps.Clone(d.Subnets)
					delete(d.Subnets, key)
					d.Conflicts = maps.Clone(d.Conflicts)
					delete(d.Conflicts, key)
					return Encode(m, d)
				}
				return edit, "delete ranges of subnet " + key, profile.Target{Entity: entity(key), Removes: []string{"ranges"}}, nil
			},
			View: func(pv []string, m *model.Model) (map[string]any, error) {
				return entryBody(m, pv[0], Ranges{}), nil
			},
		},
	}
}
