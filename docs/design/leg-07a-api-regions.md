# Leg 7a: shared networks, groups, classes, failover peers

Status: planned 2026-11-30; Dan asked to finish 8c and 7 (7a, 7b) while
mostly away. Decisions below are Claude's calls unless marked Dan, logged in
§7. Branch: `leg/7a-api-regions`, stacked on `leg/8c-reconcile-ddns`.
Plan: `docs/plans/leg-07a-api-regions.md`.

## 1. Scope

Architecture §8.2 rows for shared networks, groups, classes/subclasses and
failover peers, on the pattern of leg 6b (scope-generic options and
statements, natural keys, deletes never cascade, every write in the route
table so it is batchable, OpenAPI parity, secret sweep). Plus the 6b carries
(6b notes §6). Conditionals, events, `define` and expression JSON trees are
leg 7b. ns10 uses none of these regions.

## 2. Decisions

| Decision | Who | Cost if wrong |
| --- | --- | --- |
| Anonymous groups get a **stable Mooring ID** kept in the model (not in the file); named groups are also addressable by name. IDs survive edits, renders and re-imports of an unchanged group (assigned at import, kept across revisions) | Dan (2026-11-29) | — |
| Group ID form: `g-` + 8 lower-case hex, random, unique in the model; shown in views; never rendered into `dhcpd.conf` | Claude | a renumbering if the form changes |
| Shared networks keyed by name; subnets inside stay addressable by network (`/v1/subnets/{net}`), as today; a shared network's subnets are also listed under it | Claude (architecture §8.2) | — |
| Classes keyed by name (`class`/`vendor-class`/`user-class` spelling kept); subclasses keyed by `{class}/{data}` with data in its dhcpd text form (quoted string or hex) URL-encoded; match expressions accepted and returned as **text** in 7a (JSON trees are 7b) | Claude | 7b adds the JSON form beside the text |
| Failover peers keyed by name; deleting a peer a pool references is 409 naming the pools | Claude | — |
| Deletes never cascade: a non-empty shared network, group or class (with subclasses) is 409 naming what is in it; the same deletes in one batch succeed (L3 on the final state) | 6b rule | — |
| Placement of a new region: after the last region of the same kind in its parent, else at the end of the parent | Claude | a different default order |
| 6b carries: key secrets paired by folded key name, not region path (`draft/secrets.go`); key/zone/host/subnet lookups and the POST duplicate check walk `elsif`/`else` branches; comments get anchors in the new regions (`shared-network:`, `group:`, `class:`, `subclass:`, `failover-peer:`) and `read_only_anchor` no longer mentions "leg 7"; a shared network's last subnet can be removed together with the shared network in one batch | 6b notes §6 | — |

## 3. Endpoints

- `/v1/shared-networks`, `…/{name}`: GET/POST, GET/PATCH/DELETE; options and statements sub-resources as for subnets; `…/{name}/subnets` (list).
- `/v1/groups`, `…/{id-or-name}`: GET/POST (POST takes an optional `name` and a `parent`: `global`, `shared-network:<name>`, `group:<id>`), GET/PATCH/DELETE; options and statements; membership is moving hosts/subnets/shared networks via their own PATCH `parent` field (added in this leg).
- `/v1/classes`, `…/{name}`, `…/{name}/subclasses`, `…/{name}/subclasses/{data}`.
- `/v1/failover-peers`, `…/{name}`.

## 5. Results

(Filled in by the last task.)

## 6. Notes for later legs

(Completed by the last task.)

- `parent` in the reservation, subnet, shared-network and group views changed form in 7a: before it was the key path with ordinals (`Global/Group#0`); now it is the natural-key request form (`global`, `shared-network:NAME`, `subnet:NETWORK_PREFIX`, `group:ID`), which a PATCH accepts back (equal to the current parent: a no-op). Key, zone and class views still show the key path.
- Every group gets an ID, named ones too; named groups are also addressable by name. POST /v1/groups takes an optional client `id`, so a batch can create a group and move members into it.
- Reconcile carries group IDs by name, then by content (model JSON without IDs and comments), then by anchor path. Limit: a group whose body is edited while another group is inserted ahead of it, in one reconcile, gets a new ID.
- Shared-network POST `parent` stays read-only: POST, then PATCH `parent`.
- Upgrade: models stored before 7a decode with group IDs derived from the anchor path. A draft pending across the upgrade may show spurious `moved` effects from them (ns10 has no groups).

## 7. Decision log

1. The §2 decisions, 2026-11-30, Claude's calls while Dan was away except
   the group-ID rule (Dan, 2026-11-29).
