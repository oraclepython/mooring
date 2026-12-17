# Leg 17c2: Settings › Mooring, host-managed values, Account — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress (2026-12-13, paused by Dan):** briefs 1, 2, 3, 4a, 4b, 5 written in the scratch
workspace; task 1 stopped mid-implementation, its unreviewed work in `git stash` "leg 17c2 task 1
WIP"; ledger `.superpowers/sdd/leg-17c2-mooring-options/progress.md`. Resume: check the
stash (keep or drop), then re-dispatch task 1.

**Goal:** Mooring's own tunables (the first set) live in one settings store, editable through
`GET/PATCH /v1/settings/mooring` and Settings › Mooring, and each saved value takes effect
without a restart; the host-managed values and the API tokens are shown read-only.
Notes (rulings): `docs/design/leg-17c2-mooring-options.md`. Design:
`docs/design/2026-12-12-ui-redesign-design.md` §4.5.

Each task gets a full brief in `.superpowers/sdd/leg-17c2-mooring-options/task-N-brief.md` (scratch); the
summary here is the record. Gate: `scripts/gate.sh` → `gate: green` after every task.

## Task 1 — store (`internal/store`)
- [ ] ent schema `MooringSetting` (one row, the fields of ruling 1, `version`, `updated_at`);
      `MooringSettings` struct, `DefaultMooringSettings()`, `MooringSettingsGet/Put` copying
      `LifecycleSettingsGet/Put` (`internal/store/lifecycle.go:346-420`); `Store` interface.
- [ ] Sessions: `SessionCheck` takes idle and max (`store.go:150` constants go, callers pass
      the defaults until task 3).
- [ ] Tests: no row → defaults, version 0; put/get round-trip; `ErrStale`; a session past a
      shorter idle is refused. Commit `store: Mooring settings (leg 17c2)`.

## Task 2 — API (`internal/api/mooring_settings.go`, new)
- [ ] `GET/PATCH /v1/settings/mooring` (rulings 4, 5): environment-as-initial with `origin`,
      `If-Match`, dry run, 422 `invalid_setting` per field, 412, history, notification, SSE.
- [ ] `atomic.Pointer` on `Server`, loaded at start, replaced after a stored PATCH; change
      signal channel (ruling 6); WARN for ignored variables.
- [ ] `GET /v1/settings/host` (ruling 7) and `GET /v1/tokens` (ruling 8).
- [ ] Tests (ruling 10, API part); OpenAPI; `npm run gen:api`.
      Commit `api: Mooring settings, host values, tokens (leg 17c2)`.

## Task 3 — wiring (`internal/api`, `internal/dnsrec`, `internal/filewatch`, `cmd/mooring-api`)
- [ ] Every consumer reads the current settings (ruling 6): session check, restart wait and
      `DeployBudget`, `leasesgrid.go` `staleAfter`, history/lease/audit retention,
      `dnsrec.Runner.Writes` as a func, DNS sweep ticker, audit prune ticker, drift safety poll
      (`filewatch.Options` `SafetyPollFn` + `Reset`).
- [ ] Tests: each takes a new value without restart (ruling 10).
      Commit `api: Mooring settings take effect live (leg 17c2)`.

## Task 4 — Settings › Mooring and Account (`web/src`; briefs 4a pages, 4b Interface values)
- [ ] `/settings/mooring/[section]` (ruling 9): five editable sections + Host-managed
      (read-only); origin chips; dry run then save; confirm before `dns_writes` on; refresh on
      the `mooring-settings` event.
- [ ] `/settings/account`: tokens table, how to create/delete.
- [ ] Settings tabs DHCP server · Mooring · Host lifecycle · Account (`web/src/lib/areas.ts:61`).
- [ ] Interface values: impact-notes switch on Settings › DHCP server; default page size in
      the list query helper (`web/src/lib/listquery.ts`); time display in the shared formatter.
- [ ] vitest. Commit `web: Settings › Mooring and Account (leg 17c2)`.

## Task 5 — Playwright (`web/e2e/settings-mooring.spec.ts`)
- [ ] Change `page_size`, a list uses it; switch off impact notes, they are gone; the Account
      page lists the test token. Commit `e2e: Settings › Mooring (leg 17c2)`.

## Task 6 — controller
- [ ] Whole-branch review (sonnet), fixes, gate green, `TestEndToEndWebUI` green.
- [ ] Dan answers notes §3 (new ranges, ready settle, `dns_writes` in the UI).
- [ ] PR; merge and ns10 deploy only on Dan's go (`mooring-deploy`, backup first). On ns10
      the first PATCH freezes the environment's values into the store: check `.env` against
      the GET's `origin` before and after.
- [ ] Tracking records.
