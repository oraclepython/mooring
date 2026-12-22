# Leg 22: UI polish — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** done: 22a to 22e on 2026-12-21, 22f on 2026-12-22 (ns10 1bb209c).

**Goal:** no silent failure left in the web client, one entity-page shell, the N8 and N12 polish, and a
blocks editor. Notes (state per item, rulings 22-1 to 22-23, issue texts, decisions for Dan):
`docs/design/leg-22-ui-polish.md`.

Briefs: `.superpowers/sdd/leg-22-ui-polish/task-N-brief.md`; ledger `progress.md` beside them. Gate:
`scripts/gate.sh` after every task (its web step turns on by itself when `web/` or `openapi.json` changed).
Base: main f14c452. Sizes are estimates of the diff, tests included.

| Slice | Tasks | Branch | Needs | Ships |
| --- | --- | --- | --- | --- |
| **22a** bug fixes | 1–5 | one `fix/<n>-<slug>` each, from the latest main | issues created | web |
| **22b** one entity shell | 6–11 | `leg/22-ui-polish`, after merging main | 22a merged | web |
| **22c** serving, wording, grid, events | 12–19 | `leg/22c-serving-polish` from main | 22b merged (16, 17), 22a (15, 17, 18) | API + web |
| **22d** batch | 20–23 | `leg/22d-batch` from main | 22a; Dan's decision 1 for 20, 21 | API + web |
| **22e** API and Settings minors | 24–27 | `leg/22e-minors` from main | 22a | API + web |
| **22f** blocks editor | 28–30 | `leg/22f-blocks-editor` from main | 22b, 22d; Dan's decision 2 | web |

Leg 21c changes `internal/dhcpevent`, `dhcpsub`, `dhcpgate` and `cmd/mooring-helper`; its task 12 adds a
web label. No task here touches those packages. Tasks 4 and 18 edit `web/src/lib/stores/events.ts`: if
21c's task 12 lands first, merge main before them.

Any slice: `git fetch`, branch from (or merge) `origin/main`, never force-push. `.idea/` is never staged.

## 22a — bug fixes (each: issue, branch, PR "Fixes #n", merge)
Order 1, 2, 3, 4, 5. Task 4 needs 3 merged (same files); the others are independent.

### Task 1 — requests without an answer: `web` — `fix/<n>-lost-connection-stuck`
- [x] `answered()` in `client.ts`; `entity.ts`, `stage.ts`, the direct write calls, `ListPage` (ruling 22-2).
      ~230 lines. Commit `web: a lost connection shows a message and frees the button (fixes #<n>)`.
### Task 2 — nested blocks shown: `web` — `fix/<n>-nested-blocks-hidden`
- [x] `BlocksView.svelte` + a recursive `BlockCard.svelte`. ~120 lines. Commit
      `web: the Blocks tab shows nested blocks (fixes #<n>)`.
### Task 3 — stream reconnect: `web` — `fix/<n>-event-stream-reconnect`
- [x] `stores/drift.ts`, `DraftBar.svelte` (ruling 22-3). ~260 lines. Commit
      `web: the event stream reconnects and says when it stopped (fixes #<n>)`.
### Task 4 — DDNS failures during a reconnect: `web` — `fix/<n>-ddns-band-reconnect`
- [x] `stores/events.ts`, `stores/drift.ts` (ruling 22-4). ~110 lines. Commit
      `web: the DNS failure band counts failures missed while disconnected (fixes #<n>)`.
### Task 5 — picked address keeps typed fields: `web` — `fix/<n>-reserve-device-pick`
- [x] `ReservationForm.svelte`, `reservations/new/+page.svelte` (ruling 22-5). ~70 lines. Commit
      `web: picking an address keeps the typed fields (fixes #<n>)`.

Added after the slice review: **5b**, reads without an answer (#132, PR #134) and a stale session check (#133, PR #135).

## 22b — one entity-page shell
Order 6, 7, then 8, 9, 10 (any order, one at a time), 11.

### Task 6 — shell write guards: `web/src/lib/components`
- [x] `EntityPage.svelte` + test (ruling 22-7; B-172). ~230 lines.
      Commit `web: entity shell guards writes and names missing tabs (leg 22)`.
### Task 7 — shell extension points: `web/src/lib/components`
- [x] Header parts, tab counts, queued-step edit, Confirm outside the hidden part. Needs 6. ~220 lines.
      Commit `web: entity shell takes a header, counts and queued edits (leg 22)`.
### Task 8 — pool page: `web` (needs 7). ~-150 lines net.
- [x] Commit `web: pool page on the entity shell (leg 22)`.
### Task 9 — subnet page: `web` (needs 7). ~-120 lines net, two small components.
- [x] Commit `web: subnet page on the entity shell (leg 22)`.
### Task 10 — reservation page: `web` (needs 7). ~-130 lines net, two small components.
- [x] Commit `web: reservation page on the entity shell (leg 22)`.
### Task 11 — create pages, Global answer, links: `web` (needs 8–10). ~140 lines.
- [x] Commit `web: create pages, Global answer and link polish (leg 22)`.

Added after the slice review: **11b**, failed loads on every tab, cleared errors, Blocks loading, dialog focus, one delete at a time.

## 22c — serving, wording, grid, events
12, 13, 14, 18 and 19a are independent; 15 needs 14; 16 and 17 need 22b; 19b last (it checks the others' answers).

### Task 12 — CSP, 404s, caching: `internal/webui`. ~170 lines.
- [x] Commit `webui: 404 for missing assets, long cache, announcer style allowed (leg 22)`.
### Task 13 — gate check of the generated schema: `scripts`, `.claude/skills/mooring-brief`. ~15 lines.
- [x] Controller does it itself (no brief for a subagent needed beyond the lines in it).
      Commit `gate: compare schema.d.ts with its regeneration, not the index (leg 22)`.
### Task 14 — deployment problem titles: `internal/api`. ~110 lines.
- [x] Commit `api: deployment problems have a title in words (leg 22)`.
### Task 15 — deploy page and result: `web`. ~150 lines.
- [x] Commit `web: deploy result shows the drift differences, deploy page its load failures (leg 22)`.
### Task 16 — subnet key, rerunnable e2e: `internal/api`, `web`. ~90 lines.
- [x] Commit `api: subnet answers carry their key (leg 22)`.
### Task 17 — address grid and leases: `web`. ~130 lines.
- [x] Commit `web: address map scrolls to the lease and shows usage for large subnets (leg 22)`.
### Task 18 — events, drift and ranges minors: `web`. ~230 lines.
- [x] Commit `web: events, drift and ranges panel minors (leg 22)`.
### Task 19a — schema checker: `internal/api`, test code only. ~180 lines.
- [x] Commit `api: a schema checker for the answer tests (leg 22)`.
### Task 19b — answers match the schema: `internal/api`. ~200 lines, plus the spec gaps it finds. Needs 14, 16, 19a.
- [x] Commit `api: every GET answer is checked against the OpenAPI schema (leg 22)`.

Added after the slice review: **19c**, the leases view's note and scrolling, the events store, a stricter answers test.

## 22d — batch
20 → 21; 22 → 23; the pairs are independent except that 21 and 23 both edit `BatchSteps.svelte`: run 23 last.

### Task 20 — secrets in memory: `web/src/lib` (ruling 22-12). ~260 lines. Security: controller reads the full diff.
- [x] Commit `web: batch keeps key secrets in memory only (leg 22)`.
### Task 21 — key and zone in one batch: `web`. ~200 lines. Security: as 20.
- [x] Commit `web: key and zone go into one batch (leg 22)`.
### Task 22 — findings name their step: `internal/api`, `internal/draft`, `internal/conf/model` (ruling 22-13). ~230 lines.
- [x] Commit `api: batch findings name their step (leg 22)`.
### Task 23 — findings in the step's row: `web`. ~130 lines.
- [x] Commit `web: batch findings show at their step (leg 22)`.

Added after the slice review: **23b**, findings recognised across host renames, a log line when no step is named, a late check keeps no secret.

## 22e — API and Settings minors
Independent, except that 26 needs 25 (`skipped`).

### Task 24 — lists, catalogue, usage: `internal/api`, `internal/conf/catalogue`. ~260 lines.
- [x] Commit `api: list search, no-effect options, distinct pool usage (leg 22)`. The gate runs its dhcpd step.
### Task 25 — impact and settings: `internal/api`. ~200 lines.
- [x] Commit `api: impact survives one bad target, poll seconds are kept (leg 22)`.
### Task 26 — Settings page loads: `web`. ~130 lines.
- [x] Commit `web: DHCP settings say when notes or the catalogue are missing (leg 22)`.
### Task 27 — drift page and Leases list: `web`. ~90 lines.
- [x] Commit `web: drift page re-reads after Reconcile, lease times follow the setting (leg 22)`.

Added after the slice review: **27b**, four tests made able to fail (each proven against a broken version), the minors of the review.

## 22f — blocks editor (B-168, web only)
**No briefs yet.** They need three things settled first: the shell's tab interface as built (tasks 6, 7),
`BlockCard`'s props as built (task 2), and whether `POST /v1/draft/batch` takes a nested-block create
whose parent is created in the same batch (probe with `httptest` before briefing).

### Task 28 — block form: one component for if, switch, on and define; text fields per branch and body line;
      kept branches sent as `{"elsif": n}` / `{"case": n}`; API error paths shown at their field. ~400 lines.
### Task 29 — create, edit and delete on the Blocks tab of the shell and of Global, applied to the draft. ~300 lines.
### Task 30 — the same through the batch, `?step=` editing, and an e2e spec. ~250 lines.

## Closing each slice — controller
- [ ] 22a only, before each task: `git remote -v`, `gh auth status` (github.com, oraclepython), then create
      the issue from notes §6 and put its number in the branch, commit and PR.
- [ ] After each task: gate green, read the diff, ledger line, tally.
- [ ] Whole-slice review by a sonnet reviewer over `git diff origin/main...HEAD` (22a: per PR); fixes; gate.
- [ ] e2e: `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e -count=1 -timeout 40m`. Once for 22a
      after its last merge, then once per slice. For 22c run the Playwright specs twice on one stack (task 16).
- [ ] Manual checks in a browser against the e2e stack:
      22a: offline, then Stage and Add to batch → message, button free; stop the API for a minute → band, then
      recovery; reserve a device, type a client ID, pick another address.
      22b: each of the three pages, every tab, Delete… from a tab other than General, a queued create's page.
      22c: no CSP message in the console; `/_app/none.js` is 404; a second load takes assets from the cache;
      grid colours in dark mode; `/21` subnet.
      22d: key + zone in one batch, Test, Stage; in DevTools no secret in localStorage; reload → step marked.
      22e: Settings with `/v1/impact` blocked; Reconcile clears the list.
- [ ] PR, merge, deploy with skill `mooring-deploy` (that skill's rules on Dan's go apply). README, compose, env
      and migrations: **no change in any slice**.
- [ ] Tracking on a `docs/*` branch, `scripts/check-tracking.py` prints `ok`: finished items to `03.legs-done/`;
      B-147 and B-148 rewritten to what leg 21 still has; B-173 rewritten to the three residuals of notes §5;
      `docs/design/decisions-index.md` gets rulings 22-3, 22-12 and 22-13.
