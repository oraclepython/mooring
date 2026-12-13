# Leg 17c1: Settings › DHCP server, impact notes, provenance — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Goal:** the catalogue knows each setting's Settings section; the API answers impact notes
per scope and the last change (with its cause) per entity; the UI gets Settings › DHCP server
with notes and "set by hand" markers, and the reservations list its `origin` and `lifecycle`
filters. Mooring options are leg 17c2 (notes §1).
Notes (rulings): `docs/design/leg-17c1-settings-dhcp.md`. Design:
`docs/design/2026-12-12-ui-redesign-design.md`.

Each task gets a full brief in `.superpowers/sdd/leg-17c1/task-N-brief.md` (scratch); the
summary here is the record. Gate: `scripts/gate.sh` → `gate: green` after every task.

## Task 1 — catalogue sections (`internal/conf/catalogue`, `internal/api/catalogue.go`)
- [x] `Section` on `Entry` and on built-in options, from one table (ruling 1); a test that
      every supported parameter and permit has a known section and that the table names no
      keyword the catalogue lacks.
- [x] `section` on both catalogue endpoints; OpenAPI; `npm run gen:api`.
      Commit `catalogue: settings sections (leg 17c1)`.

## Task 2 — impact notes (`internal/api/impact.go`, new)
- [x] `GET /v1/impact` (rulings 3–5): scope walk over the draft, overriders and inheritors,
      the seven templates as constants, list cut at five names.
- [x] Tests on `testdata/conf/ns10-anon.conf` imported through the API: global
      `default-lease-time` (N1 with the draft's counts), a subnet override (N2 at global, N3
      at a host below it), a server-wide parameter (N4), a no-effect placement (N5), a
      verbatim statement (N6), a class option (N7); 400/404 cases; ETag equals the draft's.
- [x] OpenAPI. Commit `api: impact notes (leg 17c1)`.

## Task 3 — provenance (`internal/store`, `internal/api`)
- [x] Store: newest history entry per entity id for a set of ids (one query, SQLite);
      newest `global` entry per change-path prefix.
- [x] `last_change` on entity GETs, reservation list rows and `GET /v1/global` items
      (ruling 6); a test pinning the `equiv` path of a global parameter and option.
- [x] Reservation list `origin` and `lifecycle` filters, before paging (ruling 7); 400 on
      unknown values. OpenAPI. Commit `api: provenance and reservation filters (leg 17c1)`.

## Task 4 — Settings › DHCP server (`web/src/routes/settings/dhcp`)
- [x] `/settings/dhcp/[section]` for the five sections (ruling 2): items placed by catalogue
      section, typed editors from 17b, `ImpactNote` per item from `GET /v1/impact`, "set by
      hand" chip linking to the revision; Other holds unknown items read-only.
- [x] Settings area tabs: DHCP server · Host lifecycle; `/settings` → `/settings/dhcp/server`.
- [x] vitest: placement (every item appears exactly once), note shown, hand marker.
      Commit `web: Settings › DHCP server (leg 17c1)`.

## Task 5 — provenance in the UI and reservation filters (`web/src`)
- [x] "Set by hand" chip on entity General tabs (`EntityPage` and the three 17b pages);
      reservation list FilterBar gains Origin and Lifecycle selects.
- [x] vitest. Commit `web: provenance marks and reservation filters (leg 17c1)`.

## Task 6 — Playwright (`web/e2e/settings.spec.ts`)
- [x] Ruling 8: change `default-lease-time` in Settings › DHCP server, see its note and the
      draft diff; a reconciled hand edit shows "set by hand"; reservations filtered by origin.
      Commit `e2e: Settings › DHCP server (leg 17c1)`.

## Task 7 — controller
- [x] Whole-branch review (sonnet), fixes, gate green, `TestEndToEndWebUI` green.
- [ ] Dan reviews the sentence templates (ruling 5) on the PR.
- [ ] PR; merge and ns10 deploy only on Dan's go (`mooring-deploy`, backup first).
- [ ] Tracking records; 17c2 notes and plan when Dan starts it.
