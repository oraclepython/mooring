# Leg 7a: shared networks, groups, classes, failover peers — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** API coverage for shared networks, groups (stable IDs), classes/subclasses and failover peers, on leg 6b's pattern, plus the 6b carries.

**Architecture:** New resource files in `internal/api` on the scope-generic option/statement code (`scope.go`); a `Group.ID` field in the model (not rendered, kept across revisions); everything in the write route table.

**Tech Stack:** Go 1.27, the existing model, catalogue, semantic and draft pipeline.

**Spec:** `docs/design/leg-07a-api-regions.md` (binding); architecture §8.2; leg 6b design §2–§3 and notes §6.

## Global Constraints

- **Branch:** `leg/7a-api-regions` (stacked on `leg/8c-reconcile-ddns`). Never commit to `main`. Do not push.
- **ns10 is never touched.** Never read `template/`. No secret in any output; the secret sweep covers every new route.
- **Writes:** If-Match (428/412); a refused write changes nothing; a no-op is 200 `changed:false`; every write route in the route table (batchable, OpenAPI parity); deletes refuse non-empty containers (409 naming the contents).
- **Natural keys only** (group: stable ID or name); ordinals never identify.
- **Render:** ns10-anon render bytes and goldens unchanged; a group ID never appears in rendered text.
- **Code rules:** target-agnostic; every exported identifier has a doc comment; TDD with a behavioural RED.
- **Gate:** `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./...`; `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/...` on tasks touching `internal/conf`.
- **Commits:** each ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths.

## Review Focus

1. **Group IDs are stable:** unchanged across an unrelated edit, a deployment, a reconcile of an unchanged group, and a re-import; two anonymous groups with identical bodies get different IDs. Task 2.
2. **Moving a host into a group** keeps its identity (`/v1/reservations/{host}` still finds it) and its effects report the move. Task 2.
3. **Deleting a class that a pool's `allow members of` names** is refused (L3 reference) or 409 — never a dangling reference. Task 3.
4. **Secret pairing by key name** gives a `secret-changed` effect when a group above a key is added or removed. Task 5.
5. **A subclass key with binary data** (hex) round-trips in the URL. Task 3.

---

### Task 1: Shared networks
**Files:** `internal/api/sharednets.go` (+ tests), `internal/api/routes.go`, `openapi.json`. Endpoints per spec §3; options/statements via `scope.go`; `…/{name}/subnets`; delete 409 while subnets remain; batch delete of subnets + shared network succeeds. **Commit** `api: shared networks (leg 7a)`.

### Task 2: Groups with stable IDs, and `parent` moves
**Files:** `internal/conf/model` (`Group.ID`, assigned at import, kept by `json`, ignored by `equiv` and render), `internal/api/groups.go` (+ tests), reservations/subnets/shared-networks PATCH `parent`. Tests for Review Focus 1–2. **Commit** `model, api: groups with stable IDs; parent moves (leg 7a)`.

### Task 3: Classes and subclasses
**Files:** `internal/api/classes.go` (+ tests). Match expressions as text (parsed by the expression catalogue; refused with 422 on a type error); subclass data key (quoted or hex) URL-encoded; delete 409 with subclasses; Review Focus 3, 5. **Commit** `api: classes and subclasses (leg 7a)`.

### Task 4: Failover peers
**Files:** `internal/api/peers.go` (+ tests). Fields per the catalogue's failover-peer statements; delete 409 naming referencing pools. **Commit** `api: failover peers (leg 7a)`.

### Task 5: 6b carries
Secret pairing by folded key name (`draft/secrets.go`); lookups and duplicate checks walk `elsif`/`else`; comment anchors for the new regions; `read_only_anchor` message reworded. Review Focus 4. **Commit** `draft, api: 6b carries (leg 7a)`.

### Task 6: Close-out
Batch tests across the new regions (a nested config: shared network → group → hosts), OpenAPI parity, Postman (local only), docs §5/§6, Status "built, awaiting Dan's review". Full gate + `MOORING_DHCPD=1`. **Commit** `leg 7a: batches, OpenAPI, Postman, notes, status`. Stop.
