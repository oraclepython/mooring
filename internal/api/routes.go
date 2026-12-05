package api

import (
	"cmp"
	"net/http"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/profile"
	"github.com/oraclepython/mooring/internal/validate"
)

// writeRoute is one write endpoint (global, reservations, subnets, ...). The same entry
// registers the HTTP route and plans the operation inside a batch, so a
// single write and a batch operation cannot drift apart.
type writeRoute struct {
	method  string
	pattern string // ServeMux path pattern, e.g. "/v1/global/options/{name}"
	status  int    // the status of an accepted write
	// prevOp: the single route words its summary with the option's
	// current op (a batch cannot know it before its edits run).
	prevOp bool
	// plan builds the operation from the path values (in pattern order),
	// the body and the option's current op ("" when unknown). Its target is
	// what the batch refusal rules see.
	plan func(pv []string, body []byte, prevOp string) (plannedOp, error)
	// view is the single route's answer resource; nil is the global view.
	view func(pv []string, op plannedOp) func(*model.Model) (map[string]any, error)
	// location is the single route's Location header; nil is none.
	location func(op plannedOp) string
}

// writeRoutes are every write endpoint; each is also a batch operation.
var writeRoutes = []writeRoute{
	{method: http.MethodPatch, pattern: "/v1/global", plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
		p, err := opOf(editGlobalPatch(b))
		p.target.fields = present(b, map[string]string{"options": "option", "statements": "statement"})
		return p, err
	}},
	{method: http.MethodPut, pattern: "/v1/global/options/{name}", prevOp: true, plan: func(pv []string, b []byte, prev string) (plannedOp, error) {
		p, err := opOf(editGlobalOptionPut(pv[0], b, prev))
		p.target.fields, p.target.adds = one(optionKey(pv[0])), one(optionKey(pv[0]))
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/global/options/{name}", plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		p, err := opOf(editGlobalOptionDelete(pv[0]))
		p.target.fields, p.target.removes = one(optionKey(pv[0])), one(optionKey(pv[0]))
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/global/statements", plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
		p, err := opOf(editGlobalStatementPost(b))
		if err == nil {
			p.target = statementTarget(b, globalStatementAny, false)
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/global/statements", plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
		p, err := opOf(editGlobalStatementDelete(b))
		if err == nil {
			p.target = statementTarget(b, globalStatementAny, true)
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/reservations", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = hostPost(b)
			p.target = opTarget{host: id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return hostResource(op.target.host)
		},
		location: func(op plannedOp) string { return hostPath(op.target.host) }},
	{method: http.MethodPatch, pattern: "/v1/reservations/{id}",
		plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
			if err := checkID("", pv[0], model.KindHost); err != nil {
				return plannedOp{}, err
			}
			p, err := opOf(editHostPatch(pv[0], b))
			p.target.fields = present(b, map[string]string{"mac": "mac", "client_id": "client_id", "fixed_addresses": "fixed_addresses",
				"options": "option", "statements": "statement", "comments": "comments", "parent": "parent"})
			return p, err
		},
		view: hostView0},
	{method: http.MethodDelete, pattern: "/v1/reservations/{id}", view: hostView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindHost); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editHostDelete(pv[0]))
		p.target = opTarget{fields: one(""), removes: one("")}
		return p, err
	}},
	{method: http.MethodPut, pattern: "/v1/reservations/{id}/options/{name}", view: hostView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindHost); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editHostOptionPut(pv[0], pv[1], b))
		p.target.fields, p.target.adds = one(optionKey(pv[1])), one(optionKey(pv[1]))
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/reservations/{id}/options/{name}", view: hostView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindHost); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editHostOptionDelete(pv[0], pv[1]))
		p.target.fields, p.target.removes = one(optionKey(pv[1])), one(optionKey(pv[1]))
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/reservations/{id}/statements", view: hostView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindHost); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editHostStatementPost(pv[0], b))
		if err == nil {
			p.target = statementTarget(b, hostStatementAny, false)
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/reservations/{id}/statements", view: hostView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindHost); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editHostStatementDelete(pv[0], b))
		if err == nil {
			p.target = statementTarget(b, hostStatementAny, true)
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/subnets", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = subnetPost(b)
			p.target = opTarget{entity: "subnet/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return subnetResource(strings.TrimPrefix(op.target.entity, "subnet/"))
		},
		location: subnetLocation},
	{method: http.MethodPatch, pattern: "/v1/subnets/{id}", view: subnetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubnet); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editSubnetPatch(pv[0], b))
		p.target.fields = present(b, map[string]string{"options": "option", "statements": "statement", "parent": "parent"})
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/subnets/{id}", view: subnetView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubnet); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editSubnetDelete(pv[0]))
		p.target = opTarget{fields: one(""), removes: one("")}
		return p, err
	}},
	{method: http.MethodPut, pattern: "/v1/subnets/{id}/options/{name}", view: subnetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubnet); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(subnetScope(pv[0]).optionPut(pv[1], b, ""))
		p.target.fields, p.target.adds = one(optionKey(pv[1])), one(optionKey(pv[1]))
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/subnets/{id}/options/{name}", view: subnetView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubnet); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(subnetScope(pv[0]).optionDelete(pv[1]))
		p.target.fields, p.target.removes = one(optionKey(pv[1])), one(optionKey(pv[1]))
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/subnets/{id}/statements", view: subnetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubnet); err != nil {
			return plannedOp{}, err
		}
		sc := subnetScope(pv[0])
		p, err := opOf(sc.statementPost(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, false)
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/subnets/{id}/statements", view: subnetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubnet); err != nil {
			return plannedOp{}, err
		}
		sc := subnetScope(pv[0])
		p, err := opOf(sc.statementDelete(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, true)
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/pools", status: http.StatusCreated, view: poolView0, location: poolLocation,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = poolPost(b)
			p.target = opTarget{entity: poolEntity(id), adds: one(""), created: one(""), createdID: id}
			return p, err
		}},
	{method: http.MethodPatch, pattern: "/v1/pools/{id}", view: poolView0,
		plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
			if err := checkID("", pv[0], model.KindPool); err != nil {
				return plannedOp{}, err
			}
			p, err := opOf(editPoolPatch(pv[0], b))
			p.target = opTarget{entity: poolEntity(pv[0]),
				fields: present(b, map[string]string{"ranges": "range", "permits": "permit", "failover_peer": "failover", "options": "option", "statements": "statement"})}
			return p, err
		}},
	{method: http.MethodDelete, pattern: "/v1/pools/{id}", view: poolView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindPool); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editPoolDelete(pv[0]))
		p.target = opTarget{entity: poolEntity(pv[0]), fields: one(""), removes: one("")}
		return p, err
	}},
	{method: http.MethodPut, pattern: "/v1/pools/{id}/options/{name}", view: poolView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindPool); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(poolScope(pv[0]).optionPut(pv[1], b, ""))
		p.target = opTarget{entity: poolEntity(pv[0]), fields: one(optionKey(pv[1])), adds: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/pools/{id}/options/{name}", view: poolView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindPool); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(poolScope(pv[0]).optionDelete(pv[1]))
		p.target = opTarget{entity: poolEntity(pv[0]), fields: one(optionKey(pv[1])), removes: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/pools/{id}/statements", view: poolView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindPool); err != nil {
			return plannedOp{}, err
		}
		sc := poolScope(pv[0])
		p, err := opOf(sc.statementPost(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, false)
			p.target.entity = poolEntity(pv[0])
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/pools/{id}/statements", view: poolView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindPool); err != nil {
			return plannedOp{}, err
		}
		sc := poolScope(pv[0])
		p, err := opOf(sc.statementDelete(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, true)
			p.target.entity = poolEntity(pv[0])
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/shared-networks", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = sharedNetPost(b)
			p.target = opTarget{entity: "shared-network/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return sharedNetResource(strings.TrimPrefix(op.target.entity, "shared-network/"))
		},
		location: func(op plannedOp) string {
			return sharedNetPath(strings.TrimPrefix(op.target.entity, "shared-network/"))
		}},
	{method: http.MethodPatch, pattern: "/v1/shared-networks/{id}", view: sharedNetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSharedNetwork); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editSharedNetPatch(pv[0], b))
		p.target = entityTarget("shared-network/"+pv[0], present(b, map[string]string{"options": "option", "statements": "statement", "parent": "parent"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/shared-networks/{id}", view: sharedNetView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSharedNetwork); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editSharedNetDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "shared-network/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPut, pattern: "/v1/shared-networks/{id}/options/{opt}", view: sharedNetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSharedNetwork); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(sharedNetScope(pv[0]).optionPut(pv[1], b, ""))
		p.target = opTarget{entity: "shared-network/" + pv[0], fields: one(optionKey(pv[1])), adds: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/shared-networks/{id}/options/{opt}", view: sharedNetView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSharedNetwork); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(sharedNetScope(pv[0]).optionDelete(pv[1]))
		p.target = opTarget{entity: "shared-network/" + pv[0], fields: one(optionKey(pv[1])), removes: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/shared-networks/{id}/statements", view: sharedNetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSharedNetwork); err != nil {
			return plannedOp{}, err
		}
		sc := sharedNetScope(pv[0])
		p, err := opOf(sc.statementPost(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, false)
			p.target.entity = "shared-network/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/shared-networks/{id}/statements", view: sharedNetView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSharedNetwork); err != nil {
			return plannedOp{}, err
		}
		sc := sharedNetScope(pv[0])
		p, err := opOf(sc.statementDelete(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, true)
			p.target.entity = "shared-network/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/groups", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = groupPost(b)
			p.target = opTarget{entity: "group/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return groupResource(strings.TrimPrefix(op.target.entity, "group/"))
		},
		location: func(op plannedOp) string { return groupPath(strings.TrimPrefix(op.target.entity, "group/")) }},
	{method: http.MethodPatch, pattern: "/v1/groups/{id}", view: groupView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindGroup); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editGroupPatch(pv[0], b))
		p.target = entityTarget("group/"+pv[0], present(b, map[string]string{"options": "option", "statements": "statement", "parent": "parent"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/groups/{id}", view: groupView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindGroup); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editGroupDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "group/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPut, pattern: "/v1/groups/{id}/options/{opt}", view: groupView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindGroup); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(groupScope(pv[0]).optionPut(pv[1], b, ""))
		p.target = opTarget{entity: "group/" + pv[0], fields: one(optionKey(pv[1])), adds: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/groups/{id}/options/{opt}", view: groupView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindGroup); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(groupScope(pv[0]).optionDelete(pv[1]))
		p.target = opTarget{entity: "group/" + pv[0], fields: one(optionKey(pv[1])), removes: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/groups/{id}/statements", view: groupView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindGroup); err != nil {
			return plannedOp{}, err
		}
		sc := groupScope(pv[0])
		p, err := opOf(sc.statementPost(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, false)
			p.target.entity = "group/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/groups/{id}/statements", view: groupView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindGroup); err != nil {
			return plannedOp{}, err
		}
		sc := groupScope(pv[0])
		p, err := opOf(sc.statementDelete(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, true)
			p.target.entity = "group/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/classes", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = classPost(b)
			p.target = opTarget{entity: "class/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return classResource(strings.TrimPrefix(op.target.entity, "class/"))
		},
		location: func(op plannedOp) string { return classPath(strings.TrimPrefix(op.target.entity, "class/")) }},
	{method: http.MethodPatch, pattern: "/v1/classes/{id}", view: classView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindClass); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editClassPatch(pv[0], b))
		p.target = entityTarget("class/"+pv[0], present(b, map[string]string{"options": "option", "statements": "statement"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/classes/{id}", view: classView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindClass); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editClassDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "class/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPut, pattern: "/v1/classes/{id}/options/{opt}", view: classView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindClass); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(classScope(pv[0]).optionPut(pv[1], b, ""))
		p.target = opTarget{entity: "class/" + pv[0], fields: one(optionKey(pv[1])), adds: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/classes/{id}/options/{opt}", view: classView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindClass); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(classScope(pv[0]).optionDelete(pv[1]))
		p.target = opTarget{entity: "class/" + pv[0], fields: one(optionKey(pv[1])), removes: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/classes/{id}/statements", view: classView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindClass); err != nil {
			return plannedOp{}, err
		}
		sc := classScope(pv[0])
		p, err := opOf(sc.statementPost(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, false)
			p.target.entity = "class/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/classes/{id}/statements", view: classView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindClass); err != nil {
			return plannedOp{}, err
		}
		sc := classScope(pv[0])
		p, err := opOf(sc.statementDelete(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, true)
			p.target.entity = "class/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/subclasses", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = subclassPost(b)
			p.target = opTarget{entity: "subclass/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return subclassResource(strings.TrimPrefix(op.target.entity, "subclass/"))
		},
		location: func(op plannedOp) string { return subclassPath(strings.TrimPrefix(op.target.entity, "subclass/")) }},
	{method: http.MethodPatch, pattern: "/v1/subclasses/{id}", view: subclassView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubclass); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editSubclassPatch(pv[0], b))
		p.target = entityTarget("subclass/"+pv[0], present(b, map[string]string{"options": "option", "statements": "statement"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/subclasses/{id}", view: subclassView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubclass); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editSubclassDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "subclass/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPut, pattern: "/v1/subclasses/{id}/options/{opt}", view: subclassView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubclass); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(subclassScope(pv[0]).optionPut(pv[1], b, ""))
		p.target = opTarget{entity: "subclass/" + pv[0], fields: one(optionKey(pv[1])), adds: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/subclasses/{id}/options/{opt}", view: subclassView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubclass); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(subclassScope(pv[0]).optionDelete(pv[1]))
		p.target = opTarget{entity: "subclass/" + pv[0], fields: one(optionKey(pv[1])), removes: one(optionKey(pv[1]))}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/subclasses/{id}/statements", view: subclassView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubclass); err != nil {
			return plannedOp{}, err
		}
		sc := subclassScope(pv[0])
		p, err := opOf(sc.statementPost(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, false)
			p.target.entity = "subclass/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/subclasses/{id}/statements", view: subclassView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindSubclass); err != nil {
			return plannedOp{}, err
		}
		sc := subclassScope(pv[0])
		p, err := opOf(sc.statementDelete(b))
		if err == nil {
			p.target = statementTarget(b, sc.statementAny, true)
			p.target.entity = "subclass/" + pv[0]
		}
		return p, err
	}},
	{method: http.MethodPost, pattern: "/v1/failover-peers", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = peerPost(b)
			p.target = opTarget{entity: "failover-peer/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return peerResource(strings.TrimPrefix(op.target.entity, "failover-peer/"))
		},
		location: func(op plannedOp) string { return peerPath(strings.TrimPrefix(op.target.entity, "failover-peer/")) }},
	{method: http.MethodPatch, pattern: "/v1/failover-peers/{id}", view: peerView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindFailoverPeer); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editPeerPatch(pv[0], b))
		p.target = entityTarget("failover-peer/"+pv[0], present(b, map[string]string{"statements": "statement"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/failover-peers/{id}", view: peerView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindFailoverPeer); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editPeerDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "failover-peer/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPost, pattern: "/v1/option-spaces", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = spacePost(b)
			p.target = opTarget{entity: "option-space/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return spaceResource(strings.TrimPrefix(op.target.entity, "option-space/"))
		},
		location: func(op plannedOp) string { return spacePath(strings.TrimPrefix(op.target.entity, "option-space/")) }},
	{method: http.MethodPatch, pattern: "/v1/option-spaces/{id}", view: spaceView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindOptionSpace); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editSpacePatch(pv[0], b))
		p.target = entityTarget("option-space/"+pv[0], present(b, map[string]string{"code_width": "code_width", "length_width": "length_width", "hash_size": "hash_size"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/option-spaces/{id}", view: spaceView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindOptionSpace); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editSpaceDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "option-space/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPost, pattern: "/v1/option-definitions", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = defPost(b)
			p.target = opTarget{entity: "option-def/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return defResource(strings.TrimPrefix(op.target.entity, "option-def/"))
		},
		location: func(op plannedOp) string { return defPath(strings.TrimPrefix(op.target.entity, "option-def/")) }},
	{method: http.MethodPatch, pattern: "/v1/option-definitions/{id}", view: defView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindOptionDef); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editDefPatch(pv[0], b))
		p.target = entityTarget("option-def/"+pv[0], present(b, map[string]string{"code": "code", "format": "format"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/option-definitions/{id}", view: defView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindOptionDef); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editDefDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "option-def/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPost, pattern: "/v1/keys", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = keyPost(b)
			p.target = opTarget{entity: "key/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return keyResource(strings.TrimPrefix(op.target.entity, "key/"))
		},
		location: func(op plannedOp) string { return keyPath(strings.TrimPrefix(op.target.entity, "key/")) }},
	{method: http.MethodPatch, pattern: "/v1/keys/{id}", view: keyView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindKey); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editKeyPatch(pv[0], b))
		p.target = entityTarget("key/"+pv[0], present(b, map[string]string{"algorithm": "algorithm", "secret": "secret"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/keys/{id}", view: keyView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindKey); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editKeyDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "key/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPost, pattern: "/v1/zones", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			var p plannedOp
			var id string
			var err error
			p.edit, p.desc, id, err = zonePost(b)
			p.target = opTarget{entity: "zone/" + id, adds: one(""), created: one(""), createdID: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return zoneResource(strings.TrimPrefix(op.target.entity, "zone/"))
		},
		location: func(op plannedOp) string { return zonePath(strings.TrimPrefix(op.target.entity, "zone/")) }},
	{method: http.MethodPatch, pattern: "/v1/zones/{id}", view: zoneView0, plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindZone); err != nil {
			return plannedOp{}, err
		}
		p, err := opOf(editZonePatch(pv[0], b))
		p.target = entityTarget("zone/"+pv[0], present(b, map[string]string{"primary": "primary", "secondary": "secondary", "key": "key"})...)
		return p, err
	}},
	{method: http.MethodDelete, pattern: "/v1/zones/{id}", view: zoneView0, plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
		if err := checkID("", pv[0], model.KindZone); err != nil {
			return plannedOp{}, err
		}
		edit, desc := editZoneDelete(pv[0])
		return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "zone/" + pv[0], fields: one(""), removes: one("")}}, nil
	}},
	{method: http.MethodPost, pattern: "/v1/comments", status: http.StatusCreated,
		plan: func(_ []string, b []byte, _ string) (plannedOp, error) {
			id := new(string)
			p, err := opOf(commentPost(b, id))
			p.target = opTarget{entity: "comments", comment: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return commentResource(op.target.comment)
		},
		location: func(op plannedOp) string { return commentPath(*op.target.comment) }},
	{method: http.MethodPatch, pattern: "/v1/comments/{id}",
		plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
			id := new(string)
			p, err := opOf(editCommentPatch(pv[0], b, id))
			p.target = opTarget{entity: "comment/" + pv[0], fields: one(""), comment: id}
			return p, err
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return commentResource(op.target.comment)
		}},
	{method: http.MethodDelete, pattern: "/v1/comments/{id}",
		plan: func(pv []string, _ []byte, _ string) (plannedOp, error) {
			edit, desc := editCommentDelete(pv[0])
			id := pv[0]
			return plannedOp{edit: edit, desc: desc, target: opTarget{entity: "comment/" + pv[0], fields: one(""), removes: one(""), comment: &id}}, nil
		},
		view: func(_ []string, op plannedOp) func(*model.Model) (map[string]any, error) {
			return commentResource(op.target.comment)
		}},
}

// opOf is the plannedOp of an edit form's results.
func opOf(edit func(*model.Model) error, desc draft.ChangeDesc, err error) (plannedOp, error) {
	return plannedOp{edit: edit, desc: desc}, err
}

// spaceView0 and defView0 answer with the option space or definition whose
// id is the first path value.
func spaceView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return spaceResource(pv[0])
}

func defView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return defResource(pv[0])
}

// hostView0 answers with the host whose id is the first path value.
func hostView0(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
	return hostResource(pv[0])
}

// shape is the route's batch path shape: the pattern below /v1 with
// variable segments as "*" ("global options *").
func (rt writeRoute) shape() string {
	seg := strings.Split(strings.TrimPrefix(rt.pattern, "/v1/"), "/")
	for i, s := range seg {
		if strings.HasPrefix(s, "{") {
			seg[i] = "*"
		}
	}
	return strings.Join(seg, " ")
}

// vars are the names of the route's path variables, in order.
func (rt writeRoute) vars() []string {
	var out []string
	for s := range strings.SplitSeq(rt.pattern, "/") {
		if v, ok := strings.CutPrefix(s, "{"); ok {
			out = append(out, strings.TrimSuffix(v, "}"))
		}
	}
	return out
}

// writeTable is the server's write table: the core routes and, with a
// site profile, one route per profile write.
func writeTable(p profile.Profile) []writeRoute {
	table := slices.Clone(writeRoutes)
	if p == nil {
		return table
	}
	for _, w := range p.Writes() {
		table = append(table, profileWriteRoute(w))
	}
	return table
}

// profileWriteRoute is the writeRoute of a profile write.
func profileWriteRoute(w profile.Write) writeRoute {
	return writeRoute{method: w.Method, pattern: w.Pattern, status: w.Status,
		plan: func(pv []string, b []byte, _ string) (plannedOp, error) {
			edit, summary, t, err := w.Plan(pv, b)
			return plannedOp{edit: edit, desc: draft.ChangeDesc{Summary: summary},
				target: opTarget{entity: t.Entity, adds: t.Adds, removes: t.Removes}}, err
		},
		view: func(pv []string, _ plannedOp) func(*model.Model) (map[string]any, error) {
			return func(m *model.Model) (map[string]any, error) { return w.View(pv, m) }
		},
	}
}

// lookupWrite returns the write route of method and shape.
func (s *Server) lookupWrite(method, shape string) (writeRoute, bool) {
	for _, rt := range s.writes {
		if rt.method == method && rt.shape() == shape {
			return rt, true
		}
	}
	return writeRoute{}, false
}

// knownShape reports whether shape is the shape of some write route.
func (s *Server) knownShape(shape string) bool {
	return slices.ContainsFunc(s.writes, func(rt writeRoute) bool { return rt.shape() == shape })
}

// registerWrites registers the write routes whose pattern starts with
// prefix; the block routes (blockRoute) only with prefix "/v1/blocks", so
// RegisterBlocks registers every scope's block writes.
func (s *Server) registerWrites(prefix string) {
	for _, rt := range writeRoutes {
		if blockRoute(rt.pattern) != (prefix == "/v1/blocks") {
			continue
		}
		if prefix == "/v1/blocks" || rt.pattern == prefix || strings.HasPrefix(rt.pattern, prefix+"/") {
			s.HandleFunc(rt.method+" "+rt.pattern, s.writeHandler(rt))
		}
	}
}

// writeHandler is the single-request handler of rt.
func (s *Server) writeHandler(rt writeRoute) http.HandlerFunc {
	status := rt.status
	if status == 0 {
		status = http.StatusOK
	}
	return func(w http.ResponseWriter, r *http.Request) {
		var pv []string
		for _, v := range rt.vars() {
			pv = append(pv, r.PathValue(v))
		}
		prev := ""
		if rt.prevOp {
			prev = s.currentOp(r, pv[len(pv)-1])
		}
		var op plannedOp
		mk := func(b []byte) (func(*model.Model) error, draft.ChangeDesc, error) {
			var err error
			op, err = rt.plan(pv, b, prev)
			d := op.desc
			if err == nil {
				d.Body, err = effectiveBody(b, op.target.createdID)
				// A route whose plan names no method and path (profile
				// writes) is stored as requested, so a replay can run it.
				d.Method = cmp.Or(d.Method, r.Method)
				d.Path = cmp.Or(d.Path, r.URL.Path)
			}
			if err == nil && op.target.createdID != "" {
				id := op.target.createdID
				d.Prepare = func(_, base *model.Model) error {
					if !model.IDTaken(base, id) {
						return nil
					}
					return &draft.Refusal{Status: http.StatusConflict, Errors: validate.Errors{{Path: "id", Code: codeIDTaken,
						Message: "an entity of the base revision already has this id"}}}
				}
			}
			return op.edit, d, err
		}
		view := globalView
		if rt.view != nil {
			view = func(m *model.Model) (map[string]any, error) { return rt.view(pv, op)(m) }
		}
		var loc func() string
		if rt.location != nil {
			loc = func() string { return rt.location(op) }
		}
		s.applyAs(w, r, mk, view, status, loc)
	}
}
