# Leg 17b: entity pages — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Goal:** the backend gains the catalogue, structured statements, option items and the page
object on every remaining list; the UI gets typed option and statement editors and tabbed
entity pages for reservation, subnet, pool and the Global scope.
Notes (rulings): `docs/design/leg-17b-entity-pages.md`. Design:
`docs/design/2026-12-12-ui-redesign-design.md`.

Each task gets a full brief in `.superpowers/sdd/leg-17b/task-N-brief.md` (scratch); the
summary here is the record. Gate: `scripts/gate.sh` → `gate: green` after every task.

## Task 1 — value types in the catalogue (`internal/conf/catalogue`)
- [x] `ValueType` (ruling 3); `Entry.Value`; `param(...)` takes a typed argument
      (mechanical change of the 103 rows: `Flag()` → `tFlag()`, `LeaseTime()` →
      `tLeaseTime()`, …); permits `none` (pool permits: their argument type).
- [x] `OptionType(format string) ValueType` from dhcpd format strings, table-tested on every
      built-in option's format (no option ends up `record` unless it has several fields).
      Commit `catalogue: value types for parameters and option formats (leg 17b)`.

## Task 2 — catalogue endpoints (`internal/api`)
- [x] `GET /v1/catalogue/parameters`, `GET /v1/catalogue/options` (ruling 4), paged,
      `scope` and `space` filters, draft definitions included.
- [x] OpenAPI; `npm run gen:api`. Commit `api: catalogue of parameters and options (leg 17b)`.

## Task 3 — structured statements and option items (`internal/api`)
- [x] `name`/`value` on every statement in every response (one helper, used by the 17
      places that build `globalStatement`).
- [x] `{name, value}` accepted by `POST`/`DELETE …/statements`, the batch step parser and
      every `PATCH` `statements` list (ruling 1).
- [x] `items` on options out and in (ruling 2).
- [x] OpenAPI; tests per scope kind. Commit `api: structured statements and option items (leg 17b)`.

## Task 4 — page object on the remaining lists, host filters, subnet usage, B-167 backend (`internal/api`, `internal/store`)
Split into 4a (in-memory lists paged), 4b (cursor-list totals in the store, DNS findings by host), 4c (leases by host, subnet usage, B-167).
- [ ] Rulings 5, 6, 7 on the lists named there.
- [ ] B-167: forwarded headers read from the proxy's own entry, consistently;
      `Location` says `/api/v1/…` to `/api/v1` callers; empty `?subnet=` means no filter on
      every list; pools `q` matches the `10.0.10.0/24` form.
- [ ] OpenAPI. Commit `api: paging on every list, host filters, subnet usage (leg 17b)`.

## Task 5 — typed editors (`web/src/lib`)
- [ ] `catalogue` store (two GETs, cached per session, refetched on the draft event).
- [ ] `TypedField` (from a `ValueType`), `DurationInput`, `OptionsTable` (picker, "applies
      as", typed value, list items as one input each), `StatementsTable` (picker filtered by
      the backend for the scope, typed value, text fallback, ruling 12). Both keep today's
      apply / add-to-batch / step behaviour of `OptionsEditor` and `StatementsEditor`.
- [ ] B-167 UI: `listquery` caps `limit` at 500 and the pager shows a non-listed size;
      an offset past the total goes to the last page.
- [ ] vitest per component. Commit `web: typed option and statement editors (leg 17b)`.

## Task 6 — reservation entity page (`web/src/routes/network/reservations`)
- [ ] `/network/reservations/[id]/[tab]` with the tabs of ruling 9; `new`; Leases and DNS
      tabs on the host filters, paged; History paged; Lifecycle from the GET; Blocks
      read-only; unsaved-change guard on General.
- [ ] Old `/reservations/...` URLs redirect; links updated.
      Commit `web: tabbed reservation page (leg 17b)`.

## Task 7 — subnet, pool and Global pages, Overview usage (`web/src/routes`)
- [ ] `/network/subnets/[id]/[tab]`, `/network/pools/[id]/[tab]`, `/config/global/[tab]`
      (ruling 9); old URLs redirect; area tabs updated (`/config/global`).
- [ ] Overview: subnet usage card. Commit `web: tabbed subnet, pool and Global pages; subnet usage (leg 17b)`.

## Task 8 — Playwright (`web/e2e`)
- [ ] Accepted-when of the design: on a host and on a subnet, set an option through the
      typed fields (a list of two addresses) and a statement (`default-lease-time` as
      1 hour); check the draft diff shows them; tabs reachable by URL; old URLs redirect.
      Commit `e2e: typed options and statements on host and subnet (leg 17b)`.

## Task 9 — controller
- [ ] Whole-branch review (sonnet), fixes, gate green, `TestEndToEndWebUI` green.
- [ ] PR; merge and ns10 deploy only on Dan's go (`mooring-deploy`, backup first).
- [ ] Tracking records; B-168 (blocks editor) and 17b2 into the backlog timeline.
