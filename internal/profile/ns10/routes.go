package ns10

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/semantic"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/profile"
	"github.com/oraclepython/mooring/internal/validate"
)

const (
	msgKey   = "subnet key must be <network>_<prefix> or <network>_<netmask>"
	msgRange = "range must be <first>-<last> (IPv4)"
)

func refusal(status int, path, code, msg string) error {
	return &draft.Refusal{Status: status, Errors: validate.Errors{{Path: path, Code: code, Message: msg}}}
}

// canonKey validates and canonicalises a URL subnet key.
func canonKey(key string) (string, error) {
	if _, _, ok := model.ParseSubnetKey(key); !ok {
		return "", validate.Errors{{Code: "invalid_key", Message: msgKey}}
	}
	return model.CanonSubnetKey(key), nil
}

func entryBody(key string, rs Ranges) map[string]any {
	b := map[string]any{"subnet": key}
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
				e := entryBody(k, rs)
				delete(e, "subnet")
				subnets[k] = e
			}
			return map[string]any{"subnets": subnets}, http.StatusOK, nil
		}},
		{Pattern: "/v1/profile/subnets/{net}", View: func(pv []string, m *model.Model) (map[string]any, int, error) {
			key, err := canonKey(pv[0])
			if err != nil {
				return map[string]any{"message": msgKey}, http.StatusBadRequest, nil
			}
			d, err := Decode(m)
			if err != nil {
				return nil, 0, err
			}
			rs, ok := d.Subnets[key]
			if !ok {
				return map[string]any{"message": "no ranges for this subnet"}, http.StatusNotFound, nil
			}
			return entryBody(key, rs), http.StatusOK, nil
		}},
	}
}

func entity(key string) string { return "profile/ns10/subnet/" + key }

// view answers a write with the entry as it now is.
func view(key string) func([]string, *model.Model) (map[string]any, error) {
	return func(_ []string, m *model.Model) (map[string]any, error) {
		d, err := Decode(m)
		if err != nil {
			return nil, err
		}
		if rs, ok := d.Subnets[key]; ok {
			return entryBody(key, rs), nil
		}
		return map[string]any{"subnet": key}, nil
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
	const pat = "/v1/profile/subnets/{net}"
	return []profile.Write{
		{Method: http.MethodPut, Pattern: pat,
			Plan: func(pv []string, body []byte) (func(*model.Model) error, string, profile.Target, error) {
				key, err := canonKey(pv[0])
				if err != nil {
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
					subnets, _, _ := semantic.Places(m)
					n := 0
					for _, s := range subnets {
						if model.SubnetKey(s.Subnet) == key {
							n++
						}
					}
					switch n {
					case 0:
						return refusal(http.StatusNotFound, "", "not_found", "no subnet with this key")
					case 1:
					default:
						return refusal(http.StatusConflict, "", "ambiguous", "several subnets are declared with this network and netmask; the request is ambiguous")
					}
					d, err := Decode(m)
					if err != nil {
						return err
					}
					d.Subnets = maps.Clone(d.Subnets)
					if d.Subnets == nil {
						d.Subnets = map[string]Ranges{}
					}
					if st == nil && rv == nil {
						delete(d.Subnets, key)
					} else {
						d.Subnets[key] = Ranges{Static: st, Reservation: rv}
					}
					return Encode(m, d)
				}
				return edit, "set ranges of subnet " + key, profile.Target{Entity: entity(key), Adds: []string{"ranges"}}, nil
			},
			View: func(pv []string, m *model.Model) (map[string]any, error) {
				key, _ := canonKey(pv[0])
				return view(key)(pv, m)
			},
		},
		{Method: http.MethodDelete, Pattern: pat,
			Plan: func(pv []string, _ []byte) (func(*model.Model) error, string, profile.Target, error) {
				key, err := canonKey(pv[0])
				if err != nil {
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
					return Encode(m, d)
				}
				return edit, "delete ranges of subnet " + key, profile.Target{Entity: entity(key), Removes: []string{"ranges"}}, nil
			},
			View: func(pv []string, _ *model.Model) (map[string]any, error) {
				key, _ := canonKey(pv[0])
				return map[string]any{"subnet": key}, nil
			},
		},
	}
}
