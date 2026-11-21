# Leg 6b: Remaining Core Regions — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development. Steps use checkbox (`- [ ]`) syntax. Writing Go: also use modern-go-guidelines:use-modern-go.

**Goal:** Option definitions and spaces, keys, zones, subnets, pools and comments become API resources on leg 6a's write pipeline, and comments can be written safely.

**Architecture:**
- New handlers in `internal/api`: one file per resource.
- Each write is an edit func registered in the 6a route table (`internal/api/routes.go`), so batches, OpenAPI parity and the pipeline (L1–L3, SelfCheck, effects) apply automatically.
- The comment anchor fix is in `internal/conf/render`.

**Spec:** [docs/design/leg-06b-api-core-regions.md](../design/leg-06b-api-core-regions.md) (binding). Leg 6a spec and its rulings R1–R17 still bind.

## Global Constraints

- **Branch:** `leg/6b-api-core-regions`. Never commit to `main`. Do not push.
- **Secrets and test data:**
  - Never read `template/`.
  - The TSIG secret never appears in a response, log line, audit row, problem detail, diff or effect.
  - `"[REDACTED]"` anywhere in a write body gives 400.
- **Writes:**
  - Writes need If-Match: 428 when it is missing, 412 when it is stale.
  - A refused write leaves the head and the change list unchanged.
  - A write that changes nothing gives 200 with `"changed": false` and the same ETag.
- **Resources:**
  - Every write route is in the route table, so it is batchable and covered by the OpenAPI parity test.
  - Natural keys only; ordinals are never identifiers. Subnet URL key: `<network>_<prefix>`.
  - Deletes refuse a non-empty container (409 naming what is in it).
- **Code rules:** target-agnostic code; every exported identifier has a doc comment.
- **Gate:** `gofmt -l .` (empty), `go vet ./...`, `go tool staticcheck ./...`, `go test ./...`, `CGO_ENABLED=0 go build ./...`. Run `MOORING_DHCPD=1 DOCKER_CONTEXT=default go test ./internal/conf/...` on tasks that touch `internal/conf`.
- **Commits:** each message ends with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Stage explicit paths. TDD with a behavioural RED.

## Review Focus

1. A comment written through the API lands at the same anchor and position after render and re-import, including a `before` comment on a subnet's first host. A placement that cannot round-trip is a 422, never a 500. Task 6.
2. Deletes never cascade silently: a subnet with pools or placed hosts, a key a zone uses, and an option space with definitions are each refused. The same deletes inside one batch succeed. Tasks 1–4.
3. Key secrets:
   - a PATCH without `secret` keeps it;
   - `"[REDACTED]"` is refused;
   - "secret changed" appears in the write response and the diff, also for a key inside a group;
   - the secret sweep covers every new route. Task 4.
4. Subnet placement and identity: a new subnet goes after the subnet with the nearest lower network. An overlapping or inconsistent subnet is refused by L3 (S-subnet-overlap, S-subnet-mask). Hosts placed by address follow automatically. Task 1.
5. ns10 is unchanged by every task: import, findings and render bytes stay the same, except where the comment renderer fix deliberately changes blank lines. In that case the change is listed and justified, and the ns10 semantic diff stays empty. Task 6.

---

### Task 1: Subnets, and options/statements for any scope

- Generalise 6a's global/host option and statement edit funcs into scope-generic ones that take a scope locator. Global and host keep their behaviour, and their existing tests pass unchanged.
- Endpoints:
  - `GET/POST /v1/subnets`
  - `GET/PATCH/DELETE /v1/subnets/{net}`
  - `…/{net}/options/{name}` and `…/{net}/statements`
- The JSON carries `network` (CIDR), options, statements, read-only `parent` and `other`, and the list of pool keys.
- POST places the subnet at the top level, after the subnet with the nearest lower network.
- DELETE refuses while pools exist or hosts are placed in the subnet (`semantic.HostSubnet`).
- Tests:
  - placement;
  - refusals: overlap 422, bad mask 400/422, non-empty delete 409;
  - batch delete of a subnet with its hosts and pools succeeds;
  - ns10 fixture round trip.
- Commit: "api: subnets; scope-generic options and statements (leg 6b)".

### Task 2: Pools

- Endpoints: `GET/POST /v1/subnets/{net}/pools` and `GET/PATCH/DELETE …/pools/{range}` (key = first range, `low-high`), plus options and statements.
- Fields: `ranges` (list, with `dynamic_bootp`), `permits` (allow/deny lines through L2), and a `failover_peer` reference (read and write the name; peers themselves are leg 7).
- A new pool goes after the subnet's last pool.
- Tests: pool overlap (S-pool-overlap) and range outside the subnet (S-range-outside), both refused; a range change shows as one change; batch. Commit "api: pools (leg 6b)".

### Task 3: Option spaces and definitions

- Endpoints: `GET/POST /v1/option-spaces` and `GET/PATCH/DELETE …/{name}`; `GET/POST /v1/option-definitions` and `GET/PATCH/DELETE …/{space.name}`.
  - Code and format are checked with the leg 3 catalogue (R11).
  - A definition must come before its first use, so the edit places it before the first option that uses its space, and L3/SelfCheck confirm the order.
- DELETE of a space with definitions is a 409. DELETE of a definition still used by an option is refused by L3 or the catalogue (an unknown option).
- Commit "api: option spaces and definitions (leg 6b)".

### Task 4: Keys and zones

- Keys: `GET/POST /v1/keys`, `GET/PATCH/DELETE …/{name}`. The fields are `algorithm` (enum from the catalogue) and `secret` (write-only; never returned except as `"[REDACTED]"`).
- Zones: `GET/POST /v1/zones`, `GET/PATCH/DELETE …/{name}`. The fields are `primary`, `secondary` and `key` (a name reference; an unknown key is refused, S-ref-key).
- DELETE of a key that a zone uses is a 409.
- Extend `draft.SecretChanges` to keys at any depth, including inside groups. `writeResult` includes it in every write response (`secret-changed` effects).
- Tests:
  - the secret sweep over every key and zone route plus a secret rotation, covering responses, logs, audit and diff;
  - a PATCH without `secret` keeps it;
  - `"[REDACTED]"` gives 400;
  - a key inside a group (`features.conf`) shows `secret-changed`.
- Commit "api: keys and zones (leg 6b)".

### Task 5: Reservation hardware types (carried)

- `mac` stays the ethernet shortcut. Add `hardware: {"type": "ethernet|token-ring|fddi|infiniband", "address": "…"}` with the catalogue's types and lengths, so it round-trips what import accepts. Setting both `mac` and `hardware` in one request is a 400.
- Correct the leg 6a notes §7 line on duplicate `hardware` (not a gap: dhcpd refuses it too).
- Commit "api: reservation hardware types; 6a note fix (leg 6b)".

### Task 6: Comments

- **Render fix (`internal/conf/render`).** Separate a top-level section comment group from the following host's `before` comments with a blank line, by leg 1's grouping rules (`docs/design/leg-01-lexer-cst.md` §5). The leg 6a repro must render and re-import at the same anchor: a `before` comment on `host001` in ns10-anon.
  - Test: every kind and position on the first and on a middle host of a subnet, plus global, subnet, pool, zone, key and option lines.
  - Report any ns10 byte change, which must be blank lines only, with an empty semantic diff.
- **Endpoints:** `GET /v1/comments` (optional `?anchor=` filter), `POST /v1/comments` `{anchor, position, text}`, and `PATCH/DELETE /v1/comments/{id}` (PATCH can change text, position or anchor).
  - `text` must start with `#`. It is a single line with no control characters.
  - The `id` is derived as the spec says and stays stable across unrelated edits (test).
  - A placement that does not round-trip gives a 422 naming the anchor it would land on.
- Embedded `comments` fields on resources stay read-only (R17).
- Commit "render, api: comment anchors and comment endpoints (leg 6b)".

### Task 7: Batches, OpenAPI, Postman, close-out

- **Batches:** batches across the new resources work through the route table. Test "delete a subnet's hosts, pools and the subnet in one batch" and "add a key and the zone that uses it in one batch".
- **OpenAPI** covers every new route; the parity test passes.
- **Postman:** extend `testdata/postman/mooring-6a.json`, or add a `mooring-6b.json` collection, to cover the new resources. Run it against a local instance only and report pass/fail counts.
- **Gate:** the full gate, the `MOORING_DHCPD=1` run and the live tests (counts only).
- **Docs:** `docs/design/leg-06b-api-core-regions.md` gets §5 Results and §6 Notes for later legs (leg 7: shared networks, groups, classes, peers and conditionals on the same pattern). Set Status to "built, awaiting Dan's review".
- Commit "leg 6b: batches, OpenAPI, smoke run, notes, status". Stop.
