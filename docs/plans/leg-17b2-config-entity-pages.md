# Leg 17b2: DHCP config entity pages — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Goal:** the DHCP config area gets tabbed entity pages for groups, classes and subclasses,
failover peers and shared networks, and moves option definitions, keys and zones under
`/config/…` with tabs, all on one shared entity-page shell.
Notes (rulings): `docs/design/leg-17b2-config-entity-pages.md`. Design:
`docs/design/2026-12-12-ui-redesign-design.md`.

Each task gets a full brief in `.superpowers/sdd/leg-17b2/task-N-brief.md` (scratch); the
summary here is the record. Gate: `scripts/gate.sh` → `gate: green` after every task
(web tasks: `npm run check`, vitest and build as the gate runs them).

## Task 1 — group members with ids (`internal/api/groups.go`)
- [x] `members: [{kind, id, name}]` on the group resource, body order (ruling 1); tests for
      each member kind, including a nested group.
- [x] OpenAPI; `npm run gen:api`. Commit `api: group members with ids (leg 17b2)`.

## Task 2 — entity-page shell (`web/src/lib/components`)
- [x] `EntityPage.svelte` (ruling 2): load, apply (`PATCH` with the draft ETag), delete
      with confirm, write answer per tab (ruling 3), step state from the URL, `Tabs
      label="Sections"`, General kept mounted; `OtherItems.svelte` (ruling 5).
- [x] vitest: load problem, apply success/failure, delete navigates, answer clears on tab
      change. Commit `web: entity page shell (leg 17b2)`.

## Task 3 — groups (`web/src/routes/config/groups`)
- [x] List, `new`, `[id]/[tab]` with the tabs of ruling 4; Members from task 1 linked by id.
- [x] Area tabs updated. Commit `web: group pages (leg 17b2)`.

## Task 4 — classes and subclasses (`web/src/routes/config/classes`, `…/subclasses`)
- [x] Class list, `new`, `[id]/[tab]` (ruling 6); Subclasses tab with create link;
      subclass `new?class=` and `[id]/[tab]`. Commit `web: class and subclass pages (leg 17b2)`.

## Task 5 — shared networks and failover peers
- [x] `/network/shared-networks/[id]/[tab]` and `new`; list rows link there.
- [x] `/config/failover-peers` list, `new`, `[id]/[tab]` (ruling 7).
      Commit `web: shared-network and failover-peer pages (leg 17b2)`.

## Task 6 — option definitions, spaces, keys, zones under `/config`
- [x] Move to the URLs of ruling 4 on `ListPage` and `EntityPage`; old URLs redirect
      (`canonicalForm` covers queued batch forms); old route files removed.
- [x] Area tabs final (G2 order). Commit `web: option definitions, keys and zones under /config (leg 17b2)`.

## Task 7 — Playwright (`web/e2e`)
- [x] Create a group, set an option through the typed fields and a statement; a class with
      a subclass; a failover peer; check the draft diff; tabs reachable by URL; old
      `/keys` and `/option-defs` URLs redirect. Commit `e2e: DHCP config entity pages (leg 17b2)`.

## Task 8 — controller
- [x] Whole-branch review (sonnet), fixes, gate green, `TestEndToEndWebUI` green.
- [x] PR; merge and ns10 deploy only on Dan's go (`mooring-deploy`, backup first).
- [x] Tracking records; backlog entry for moving the 17b pages onto `EntityPage`.
