# Leg 13b: the API and the web UI address entities by id — implementation plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (sonnet subagents, controller verifies). Each task is dispatched from a brief in `.superpowers/sdd/leg-13b-entity-ids-api/task-N-brief.md` (skill `mooring-brief`); the briefs are binding and carry the exact anchors.

**Goal:** every API path, request and answer names entities by their `<kind>=<uuid>` id; a batch can create an entity and change it in later steps; the web UI follows, family by family, so `scripts/gate.sh --web` stays green at every commit.

**Architecture:** 13a put an `ID` on every model entity. 13b adds a find-by-id layer (`model.FindByID`), a path-id check shared by every route (`invalid_id` 400, `wrong_kind` 400, 404), `POST /v1/ids`, and moves each family's routes in `internal/api/routes.go` (the `writeRoutes` table drives single writes and batch ops alike) from natural keys to ids; batch targets key on ids, so rename-following goes. Each family's web pages move in the same task (the generated `schema.d.ts` is type-checked by the gate).

**Tech Stack:** Go; SvelteKit/TS (`web/`), openapi-fetch; vitest.

**Spec:** `docs/design/2026-12-04-entity-ids-design.md` §5.5, §5.7, §5.8 (13b and the web part of 13c); leg-13a notes §6 (carries). Notes: `docs/design/leg-13b-entity-ids-api.md`.

## Global Constraints

- Ids exactly as 13a (`model.ParseID`, `model.KindOf`); the global scope stays `/v1/global` with no id (D-8); options and statements stay `…/{id}/options/{name}`, `…/{id}/statements` (Dan).
- Path id checks, in order: malformed → 400 `invalid_id`; kind not the route's → 400 `wrong_kind`; unknown → 404. A removed name path (e.g. `/v1/reservations/dcasus`) therefore answers 400 `invalid_id`.
- `POST /v1/ids` `{"kind": "<kind>"}` → 200 `{"id": "<kind>=<uuid>"}`, stateless; unknown kind → 400 `invalid_kind`; needs auth like any route, no `If-Match`.
- Create bodies may carry `id`: malformed 400 `invalid_id`; wrong kind 400 `wrong_kind`; its uuid part used by any entity of any kind in the draft or the base → 409 `id_taken`; absent → server assigns. Answers and `Location` carry the id.
- Every entity in every answer and list carries `id` (read-only on PATCH: sending it → 400 `read_only`); lists accept `?name=` (exact).
- References in requests and answers are ids: `parent` (`"global"` or an id), a pool's `subnet`, a subclass's `class`, a zone's `key`, a pool's `failover_peer`, permit lists' classes. The model keeps names (13a-1); renaming a key, class or failover peer rewrites every structural reference in the same change, listed in the effects.
- Web: ids go into URLs unencoded through one helper that refuses characters outside `[a-z0-9=-]`; a create's **Add to batch** first calls `POST /v1/ids`; **Apply to draft** sends no id; the batch queue key becomes `mooring-batch-v2` and an old queue is shown once for re-entry, then dropped.
- No secrets in output; never read `template/`; never touch ns10; branch `leg/13b-entity-ids-api`; explicit paths; gate `scripts/gate.sh --web` prints `gate: green`, run bare. Trailer `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.

## Review Focus

1. Batch: rename a reservation, then set its option and change its statement in later steps → tests and stages (Dan's case; Task 7 `TestBatchRenameThenEditByID`).
2. Batch: create a host with an id from `POST /v1/ids`, then set its option → stages; the same two steps in reverse order → refused on step 1 with `created_later` naming step 2 (Task 7).
3. An old name path → 400 `invalid_id`, never a 404 that looks like "not found" (Task 1).
4. Renaming a TSIG key used by a zone → the zone still references it (rendered `key` line follows), effects list the zone (Task 5).
5. A web reservation page reached by id survives a rename (same URL before and after) (Task 2 vitest).

---

### Task 1: Id foundation (internal/api, internal/conf/model, web/src/lib)
`model.FindByID(m, id) (it any, path string, ok bool)`; the shared path-id check; `POST /v1/ids`; `id` on every entity in every view and list; `?name=` on lists; `parent` read and written as `"global"` or an id (`parents.go`); OpenAPI; web: `idPath(id)` helper, regenerate `schema.d.ts`, keep pages compiling (parent selects send ids). Tests: ids endpoint (each kind, unknown kind), path check order, `?name=`, parent round-trip by id. Commit `api: entity id foundation, POST /v1/ids, ids in answers (leg 13b)`.

### Task 2: Reservations by id (API + web)
`/v1/reservations/{id}` and its options/statements; create with `id` (`id_taken` across kinds); host batch targets keyed by id (rename-following for hosts removed); the read-only `subnet` field becomes the subnet's id plus `subnet_label` (network/prefix) for display; web `/reservations/[id]`, list links by id, Add to batch on the new form gets an id first; queue key `mooring-batch-v2` with the one-time notice. Commit `api, web: reservations by id (leg 13b)`.

### Task 3: Subnets, pools and the site profile by id (API + web)
`/v1/subnets/{id}`; pools flat `/v1/pools/{id}`, `POST /v1/pools` with `subnet` (id); `/v1/profile/subnets/{id}` and the profile's stored data re-keyed by subnet id on read (upgrade-on-read, as 13a); web subnet and pool pages. Commit `api, web: subnets, pools and profile by id (leg 13b)`.

### Task 4: Shared networks, groups, classes, subclasses, failover peers by id (API)
Their routes by id; subclasses flat `/v1/subclasses/{id}`, `POST /v1/subclasses` with `class` (id); no web pages exist for these yet (10d). Commit `api: shared networks, groups, classes, subclasses, peers by id (leg 13b)`.

### Task 5: Keys, zones, option spaces, option definitions by id; references and rename cascade (API + web)
Their routes by id; zone `key`, pool `failover_peer`, permit classes, subclass `class` as ids in requests and answers; renaming a key, class or failover peer rewrites the references (effects list each); web keys/zones and option-defs pages. Commit `api, web: keys, zones, option definitions by id, references follow renames (leg 13b)`.

### Task 6: Blocks, comments, findings (API)
`/v1/{family}/{id}/blocks`; comment anchors name their owner by id; a comment whose text matches the marker → 400 `reserved_comment`; findings and effects carry `id` beside `subject`; web comments page shows anchors by name via the answer. Commit `api: blocks and comments by id, findings carry ids (leg 13b)`.

### Task 7: Batch rules and identity reporting (API + web)
Batch checks before anything runs: `wrong_kind`, `created_later` (message `<id> is created at step N; move this step after it`), `id_taken` for a second create; batch and dry-run answers gain `entities` (`id`, `kind`, `steps`, `created_at`, `deleted_at`); import, reconcile and drift answers carry the `W-id-*` findings and reconcile's `identities`; batch page groups by entity; Go and web e2e updated (`deploy/e2e`). Commit `api, web: batch checks by id, identity reporting (leg 13b)`.

---

Close-out: whole-branch sonnet review, one fix wave, `mooring-checkpoint`. Leg 13c = the ns10 upgrade and the first deployment that writes the markers, each step behind Dan's go.
