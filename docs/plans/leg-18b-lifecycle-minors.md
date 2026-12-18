# Leg 18b: Lifecycle minors — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** planned 2026-12-18; building on Dan's go of 2026-12-18 ("17d-17e, then 18b. Plan, implement, merge and deploy without asking").

**Goal:** close the 15e/15d/18a residuals: one mismatch notice a day, host watches by MAC, keyed
daily notices, pending deletions named, periodic and finer outage compaction, and the kept minors.
Notes (rulings): `docs/design/leg-18b-lifecycle-minors.md`.

Branch `leg/18b-lifecycle-minors` from `main` 4507e98 (17e merged). Briefs:
`.superpowers/sdd/leg-18b-lifecycle-minors/task-N-brief.md`. Gate `scripts/gate.sh --web` after every task. No migration.

## Task 1 — recorder (`internal/api`)
- [x] mismatch once per (host, MAC) per 24 h; host watch by MAC (rulings 1, 2).
      Commit `lifecycle: one mismatch notice a day, host watch by MAC (leg 18b)`.
## Task 2 — deletion (`internal/api`)
- [x] rows instead of pairs; keyed `notifyDaily`; pending ids in the waiting notice (rulings 3–5).
      Commit `lifecycle: rows to deletion, keyed daily notices, pending ids (leg 18b)`.
## Task 3 — retention (`internal/store`, `internal/api`)
- [x] compaction merges gaps < 24 h; engine retention once a day (ruling 6).
      Commit `lifecycle: daily retention, compact gaps under a day (leg 18b)`.
## Task 4 — store and API minors (`internal/store`, `internal/api`)
- [x] WatchCreate checks, WatchUpdate Auto, PATCH validation and auto, strict `unread`, engine test controls (ruling 7).
      Commit `api: watch and notification minors, engine test controls (leg 18b)`.
## Task 5 — DNS tests (`internal/api`, `cmd/mooring-api`, `internal/dnsrec`)
- [x] DNSEvent errors, dns-probe on base, TestPlan reverse zones, glue mutation check (ruling 7).
      Commit `dns: event error, probe base and plan zone tests (leg 18b)`.
## Task 6 — web (`web/src`)
- [x] notification errors, bell on SSE open/logout, aria count, guard test, load more, "1 day", tablist (ruling 7).
      Commit `web: notification fixes, load more, day plural (leg 18b)`.
## Task 7 — e2e (`deploy/e2e`)
- [x] lifecycle steps 3–4 without a lease; history checks pinned (ruling 7).
      Commit `e2e: lifecycle without a lease, pinned history (leg 18b)`.
## Task 8 — controller
- [x] Whole-branch review (sonnet), fixes, gate green, e2e green; notes §6; PR; Dan's "merge"; ns10 upgrade via `mooring-deploy` on Dan's go; tracking (B-159, B-175, B-176, B-161, B-153, B-157; N4 done); checkpoint.
