# Leg 21: Event and history edges — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** planned 2026-12-18; building on Dan's go of 2026-12-18 (plan N1, N5 and N8 with an opus planner and opus reviewer, implement with sonnet, open PRs, merge and deploy).

**Goal:** close the N5 edges: case-insensitive MAC filter, retention that keeps `loaded_at`,
an honest change history (gaps, backfill hint, comments notice), a spool that heals from damage
found while streaming, health under load, and the smaller event/gate edges. Notes (rulings
1–22, open questions): `docs/design/leg-21-event-history-edges.md`.

Briefs: `.superpowers/sdd/leg-21-event-history-edges/task-N-brief.md`; ledger `progress.md`
beside them. Gate `scripts/gate.sh` after every task (`--web` where the task changes `web/` or
`internal/api/openapi.json`; the gate also turns it on by itself then). Base: main 053f780.

**21a (ships first)** — tasks 1–2, each on its own branch from the latest `origin/main`
(`git fetch` first), one PR each "Fixes #n", merged before 21b starts. Controller creates the
issue first (task 13 step 1).
**21b** — tasks 3–6 on `leg/21-event-history-edges` after `git rebase origin/main` (the branch
then holds only these notes/plan). Order 3, 4, 5, 6. Migration 0019 in task 3.
**21c** — tasks 7–12 on `leg/21c-event-edges`, created from `origin/main` after 21b merged.
Order 7, 8, 9, 10, 11, 12 (9 needs 7; 12 needs 10).
**21d** — built right after 21c; briefs written after 21c's review (ruling 22). N5 closes after 21d.

## Task 1 — B-146: `internal/api` + `web` — branch `fix/<n>-events-mac-case`
- [ ] API lower-cases and trims `mac`; web store lower-cases query and live compare (ruling 2).
      Commit `events: MAC filter ignores case (fixes #<n>)`. Gate `--web`. PR "Fixes #<n>".
## Task 2 — B-142 retention: `internal/store` — branch `fix/<n>-keep-dhcpd-started`
- [ ] `DhcpEventsPrune` keeps the newest `dhcpd-started` (ruling 3).
      Commit `store: event retention keeps the newest dhcpd-started (fixes #<n>)`. PR "Fixes #<n>".
## Task 3 — `internal/store` (21b)
- [ ] Ent `HistoryGap`, migration `0019_history_gaps.sql`; `HistoryGapAdd`, `HistoryGaps`,
      `HistoryGapExists`; `PruneHistory` prunes gaps; `HistoryQuery.RevisionID`; `q` skips `ips`
      on JSON punctuation; cursor test across times (rulings 4, 8).
      Commit `store: history gaps and revision filter (leg 21)`.
## Task 4 — `internal/api` + `cmd/mooring-api` (21b)
- [ ] `historyHook` (gap on failure), backfill gap + `backfilling`, `HistoryCheckUnrecorded`
      wired before serving, `gaps`/`backfilling` in `GET /v1/history`, OpenAPI + `schema.d.ts`
      (rulings 5, 6). Commit `api: change history reports its gaps (leg 21)`. Gate `--web`.
## Task 5 — `internal/api` (21b)
- [ ] Restore `not_restored` + comments-only refusal; backfill window `AddDate`; history prune on
      the audit sweep; OpenAPI + `schema.d.ts` (rulings 7, 8).
      Commit `api: restore says when comments stay behind (leg 21)`. Gate `--web`.
## Task 6 — `web` (21b)
- [ ] HistoryList: gaps band, backfilling line, comments notice (rulings 6, 7).
      Commit `web: history shows gaps, backfill and comment notices (leg 21)`. Gate `--web`.
## Task 7 — `internal/dhcpevent` spool + server (21c)
- [x] Rollover cleanup, torn-tail log, docs; damage while reading → `ErrSpoolCorrupt` +
      `Damaged()`; health over the cap (rulings 9, 10, 12).
      Commit `dhcpevent: spool damage heals, health passes the connection cap (leg 21)`.
## Task 8 — `internal/dhcpevent` parser + follower (21c)
- [x] Invalid IPv4 dropped, `in-addr.arpa` any case; late die dropped (rulings 13, 14).
      Commit `dhcpevent: stricter IPs, one death per die (leg 21)`.
## Task 9 — `cmd/mooring-helper` + `deploy/README.md` (21c)
- [x] Spool log wired; interrupted quarantine resumes; on `Damaged()` the publisher stops, quarantines the spool (`quarantineSpool`) and exits
      (rulings 10, 11). Commit `helper: spool damage found while streaming heals (leg 21)`.
## Task 10 — `internal/store` (21c)
- [x] `ReceivedAt` kept; int64 guard; `BeforeID` doc; `DeploymentLatestApplied` (rulings 15, 16).
      Commit `store: event store edges, latest applied deployment (leg 21)`.
## Task 11 — `internal/dhcpsub` (21c)
- [x] Zero time → receive time; `retry_in`; gate stays closed while the store fails
      (rulings 15, 17, 19). Commit `dhcpsub: no gate while the store fails (leg 21)`.
## Task 12 — `internal/dhcpgate` + `internal/api` + `cmd/mooring-api` + web label (21c)
- [x] Reason `not-ready`; check bound; `DeploymentLatestApplied` wiring; SSE `dhcpd` on start;
      quiet nudge when leases is not listening (rulings 16, 17, 18).
      Commit `gate: not-ready reason, bounded check; quiet leases nudge (leg 21)`. Gate `--web`.
## Task 13 — controller
- [ ] 21a: for each of tasks 1–2 **create the GitHub issue first** (`gh issue create`, after
      `git remote -v` and `gh auth status` show github.com / oraclepython; example values only, no
      real host names, MACs or config). Titles: "Events MAC filter is case-sensitive" (body: a
      filter `mac=AA:BB:CC:00:00:01` finds nothing because dhcpd logs lower case) and "Event
      retention can drop the only dhcpd-started of a long-running dhcpd" (body: after 90 days
      `loaded_at` is empty and `stale` cannot show). Pass `<n>` to the dispatch. Then per task:
      gate green + diff read, push the `fix/` branch, PR "Fixes #n", merge (Dan's go
      2026-12-18). On the leg branch commit the notes and plan only (explicit paths, not
      `.idea/`), then `git rebase origin/main`.
- [ ] 21b: verify task 3's migration touches only `history_gaps`; task 4: the hook still
      returns its error (problem line kept), the start-up check runs before the lifecycle engine starts and does nothing
      while the history is empty, gaps are masked; task 5: `not_restored` only on 2xx.
- [ ] 21c: read the full diffs of tasks 7, 9, 11, 12 (pipeline): `Damaged()` closed once and only
      for `ErrSpoolCorrupt`; quarantine only on `errors.Is(err, ErrSpoolCorrupt)` or `Damaged()`, after the spool is closed; the
      over-cap path answers only `health`; no new timer besides `overCapWait`/`checkTimeout`
      deadlines; the gate opens after a store failure only after a successful write.
- [ ] Per part: whole-branch sonnet review with `review-package.diff`; fix waves on sonnet; gate
      green; full e2e `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e -count=1 -timeout 40m`
      green; PR; merge (Dan's go).
- [ ] Deploy via `mooring-deploy` (ruling and checks in notes §5): **data backup first**
      (migration 0019); one upgrade after 21c, or after 21b and again after 21c.
- [ ] Notes §7 results; tracking on a `docs/*` branch (`scripts/check-tracking.py` → `ok`):
      done when merged and deployed: B-146, B-149, B-150, B-133, B-142, B-145; B-182 items 1–4
      (B-182 done); B-134 (late die; stall accepted); B-143 (eviction moves to a 21d/N12 item);
      B-151 except its tests; B-132 except the probe; B-144 `retry_in`, B-136 item 2 (already
      covered). Rewrite the partly done files to their residuals (B-132 probe, B-136 rest,
      B-143 eviction, B-144 tests, B-151 tests) and keep B-147, B-148, B-138, B-181 open;
      N5 stays in progress until 21d is done; then write the 21d briefs; checkpoint.

## 21d (written 2026-12-22, rulings 23–28) — branch `leg/21d-web-test-minors`
- [ ] **Task 14** — slow SSE clients keep their stream: lossy `dhcp-event`, owed `dhcp-events-missed`,
      web re-read; back-off as fields. Commit `events: a slow client misses events, not its stream (leg 21)`.
- [ ] **Task 15** — gate reason `restarting`; tests: restart error branches, hook on interrupted /
      not adopted / failing row updates, gate through the real wiring.
      Commit `gate: a restart has its own reason (leg 21)`.
- [ ] **Task 16** — unprintable client name dropped, prefix tests; tests: first-run baseline, last page,
      cursors, failed prune, backfill; e2e: dead publisher is unhealthy, restart test cleans up.
      Commit `tests: event, history and e2e gaps (leg 21)`.
- [ ] **Controller** — join, gate `--web`, sonnet review of the whole branch, full e2e, PR, merge,
      deploy (no migration, no compose or env change), tracking; N5 closes.
