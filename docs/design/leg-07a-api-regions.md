# Leg 7a: shared networks, groups, classes, failover peers

Status: built, awaiting Dan's review (2026-11-30); planned 2026-11-30, when
Dan asked to finish 8c and 7 (7a, 7b) while mostly away. Decisions below are Claude's calls unless marked Dan, logged in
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
| Failover peers keyed by name; deleting a peer a pool references is refused by L3 (422 `S-ref-peer`, naming the pool), as deleting a class a permit, subclass or add names is (422 `S-ref-class`); a batch deleting the references first succeeds (amended in the final review, §7 item 5) | Claude | — |
| Deletes never cascade: a non-empty shared network, group or class (with subclasses) is 409 naming what is in it; the same deletes in one batch succeed (L3 on the final state) | 6b rule | — |
| Placement of a new region: after the last region of the same kind in its parent, else at the end of the parent | Claude | a different default order |
| 6b carries: key secrets paired by folded key name, not region path (`draft/secrets.go`); key/zone/host/subnet lookups and the POST duplicate check walk `elsif`/`else` branches; comments get anchors in the new regions (`shared-network:`, `group:`, `class:`, `subclass:`, `failover-peer:`) and `read_only_anchor` no longer mentions "leg 7"; a shared network's last subnet can be removed together with the shared network in one batch | 6b notes §6 | — |

## 3. Endpoints

- `/v1/shared-networks`, `…/{name}`: GET/POST, GET/PATCH/DELETE; options and statements sub-resources as for subnets; `…/{name}/subnets` (list).
- `/v1/groups`, `…/{id-or-name}`: GET/POST (POST takes an optional `name` and a `parent`: `global`, `shared-network:<name>`, `group:<id>`), GET/PATCH/DELETE; options and statements; membership is moving hosts/subnets/shared networks via their own PATCH `parent` field (added in this leg).
- `/v1/classes`, `…/{name}`, `…/{name}/subclasses`, `…/{name}/subclasses/{data}`.
- `/v1/failover-peers`, `…/{name}`.

## 5. Results

- **Routes:** shared networks (with options, statements and their subnet
  list), groups (by ID or name; optional client `id` on POST), classes and
  subclasses, failover peers; every write in the route table, so all are
  batchable. Hosts, subnets, shared networks and groups move through their
  own `parent` field.
- **Batches across the new regions** (`TestBatchNestedRegions`, nested
  config): one batch creates a shared network with its first subnet (a lone
  shared network is 422 S-sharednet-empty), a group with a client id inside
  it, moves two hosts into the group and adds a class with two subclasses;
  a second batch deletes all of it. A batch applies in order: contents go
  before their container; a container first is 409 at that operation and
  nothing changes. Each container delete alone is 409; the shared network's
  last subnet alone is 422 S-sharednet-empty.
- **Class expressions:** dhcpd -t (the pinned build) accepts `match if`
  with `match` in one class (`match if` gates the submatch) and refuses two
  `match if`, two `match`, or `match` with `spawn with` (one submatch
  slot). Mooring now refuses the last (409 `exists` on a statement POST,
  add or replace; 422 `duplicate` within one body) and accepts the first.
  A match expression naming a custom option is parsed after the model's
  option definitions at edit time (as late options are); replace and delete
  of one are tested.
- **Parent labels:** a key, zone, class or subclass inside a conditional
  shows `parent: "path:<model path>"` (read-only; `parseParent` refuses
  it); the pool view's parent is `subnet:NETWORK_PREFIX`.
- **Tests added in the close-out:** secret sweep with a successful
  shared-network batch, an option PUT and GETs of one network and its
  subnets; `range` refused in a shared network (422 `wrong_kind`, by POST,
  PATCH and statement POST); inline and trailing comments on every new
  region anchor.
- **OpenAPI:** parity test passes; parent descriptions (key, zone, class,
  subclass, pool) and the class POST and statement POST summaries updated.
- **Postman CLI 1.73** (`testdata/postman/mooring-7a.json`, local
  `mooring-api serve` on 127.0.0.1, temp data dir, throwaway token, `-k`):
  25 requests, 25 test scripts, 50 assertions, 0 failed. It imports
  `ns10-anon.conf`; checks the lone shared network and lone peer 422s;
  creates a shared network, its subnet, a group by client id and a host in
  it in one batch; a class with a subclass, a peer with its pool in one
  batch; the `range`, `spawn with`, non-empty and S-ref-peer refusals; an
  inline comment on the shared network; then removes everything in one
  batch, after which the draft diff is empty. The server log held neither
  token nor secret nor a WARN or ERROR; the instance was stopped.
- **Gate:** `gofmt -l .` empty; `go vet`, `go tool staticcheck`,
  `go test ./...` and `CGO_ENABLED=0 go build ./...` clean;
  `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/...`
  passes. ns10-anon goldens unchanged.

## 6. Notes for later legs

- `parent` in the reservation, subnet, shared-network and group views changed form in 7a: before it was the key path with ordinals (`Global/Group#0`); now it is the natural-key request form (`global`, `shared-network:NAME`, `subnet:NETWORK_PREFIX`, `group:ID`), which a PATCH accepts back (equal to the current parent: a no-op). Key, zone, class, subclass, peer and pool views use the same form, read-only; inside a conditional or its branches the parent is `path:<model path>` (read-only, refused by `parseParent`; 7b replaces it).
- Every group gets an ID, named ones too; named groups are also addressable by name. POST /v1/groups takes an optional client `id`, so a batch can create a group and move members into it.
- Reconcile carries group IDs by name, then by content (model JSON without IDs and comments), then by anchor path. Limit: a group whose body is edited while another group is inserted ahead of it, in one reconcile, gets a new ID.
- Shared-network POST `parent` stays read-only: POST, then PATCH `parent`.
- Shared-network names are matched case-insensitively (ASCII fold,
  `sharedNetID`) for lookup and the duplicate check. That is Mooring's
  choice, stricter than dhcpd: dhcpd -t on the pinned image accepts
  `shared-network a` beside `shared-network A`, and even two with the same
  exact name (probe 2026-12-01). The API never creates such a pair; an
  imported file holding one imports, and those shared networks are then
  reachable only as `ambiguous` (409) until the file is fixed. Class and
  peer names match exactly.
- Failover peers are created by a batch together with a pool that names
  them: a lone POST is always 422 (S-peer-unused or S-ref-peer). A peer
  whose statements dhcpd -t refuses is 422 S-peer-incomplete (no peer
  address; a primary, the default role, without split or hba, or without a
  non-zero mclt; a secondary with split or hba). A pool
  that names a peer declared later in the file (a forward reference)
  counts as use.
- `commentCheck` runs before `render.Compare` in the pipeline, so a render
  defect that changes structure surfaces as 422 `anchor_moved`, not as a
  render mismatch. Pre-existing; worth reordering if it misleads.
- `SecretChanges` pairs key secrets by folded name and ordinal: the API
  refuses a second key of one name, but an imported file may declare one
  several times, and then a reorder or delete of those duplicates can
  report the change on the wrong declaration (paths only, never values).
- A file with `match` and `spawn with` in one class (refused by dhcpd -t)
  is refused at import (S-class-submatch); the API's submatch slot refuses
  the pair before L3. A subclass of a class with no `match` or `spawn with`
  never matches (dhcpd -t accepts it): S-subclass-dead warns at import and
  on the writes that make one. A redeclared failover peer is refused at
  import (S-peer-dup); the API's POST already answers 409.
- A subnet or shared network may not be moved or created into a group
  whose nearest enclosing region past groups is a subnet or shared
  network, nor may a group holding one be moved there (422
  `invalid_parent`): dhcpd -t accepts those nestings but treats them
  specially.
- Only class expressions are parsed after the model's option definitions;
  other statements (in any scope) are parsed without them, so one whose
  expression names a custom option is likely refused at the write (not
  tested). Leg 7b's expression work should parse every statement after the
  definitions.
- Batch deletes run in order: a container's contents must come before it.
- Upgrade: models stored before 7a decode with group IDs derived from the anchor path. A draft pending across the upgrade may show spurious `moved` effects from them (ns10 has no groups).

## 7. Decision log

1. The §2 decisions, 2026-11-30, Claude's calls while Dan was away except
   the group-ID rule (Dan, 2026-11-29).
2. Class expressions (Task 6, Claude): the routed ruling assumed dhcpd
   allows one match per class; dhcpd -t on the pinned image accepts
   `match if` with `match` and refuses `match` with `spawn with` (both set
   the submatch), so Mooring refuses only the latter (409 `exists`) and
   keeps `match if` + `match` writable. Cost if wrong: none, dhcpd -t is
   the reference.
3. Custom options in class match expressions are parsed at edit time after
   the model's definitions (Task 6, Claude), as options already were.
   Other statement kinds wait for 7b. Cost if wrong: a refused write.
4. A key, zone, class or subclass in a conditional shows `path:<model
   path>` as its parent (Task 6, Claude, from the Task 5 review). Cost if
   wrong: one field form that 7b replaces.
5. Final review fixes (2026-12-01, Claude). §2 amended: deleting a
   referenced failover peer or class is 422 from L3 (`S-ref-peer`,
   `S-ref-class`), not 409; the code always did this. New L3 checks, each
   probed against dhcpd -t on the pinned image: S-peer-incomplete,
   S-peer-dup and S-class-submatch refuse (dhcpd refuses); S-subclass-dead
   warns (dhcpd accepts, the subclass never matches). The probes showed
   that a peer with no role is a primary to dhcpd, and that a secondary
   with `load balance max seconds` (but no split or hba) is accepted, so
   neither is refused. Shared-network case folding is kept and documented
   as stricter than dhcpd (§6). Nested-network parents are refused as
   `invalid_parent`, the existing parent error code. Cost if wrong: a
   refused write or import that dhcpd would have accepted.
