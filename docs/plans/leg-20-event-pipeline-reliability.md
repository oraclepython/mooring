# Leg 20: Event pipeline reliability — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** planned and built 2026-12-18 (20a merged #105–#107; 20b tasks 4–8 + review fixes done); controller close-out in progress; building on Dan's go of 2026-12-18 (plan N1, N5 and N8 with an opus planner and opus reviewer, implement with sonnet, open PRs, merge and deploy).

**Goal:** no silent event loss across a helper spool reset (spool epoch in protocol and cursor),
self-healing corrupt cursor/spool, helper health that sees Docker, one gap per recreated
container, load-independent dhcpevent tests, and the e2e fixes #96/#97. Notes (rulings 1–13):
`docs/design/leg-20-event-pipeline-reliability.md`.

Briefs: `.superpowers/sdd/leg-20-event-pipeline-reliability/task-N-brief.md`; ledger
`progress.md` beside them. Gate `scripts/gate.sh` after every task (it runs the pinned-dhcpd step
by itself for `internal/dhcpevent` changes); no `--web` (no web or OpenAPI change).

**20a (ships first)** — tasks 1–3, each on its own branch from the latest `origin/main`
(`git fetch` first), one PR each with "Fixes #n", merged before 20b starts. They are independent;
run them in order 1, 2, 3.
**20b** — tasks 4–8 on `leg/20-event-pipeline-reliability`, after
`git rebase origin/main` (the branch then holds only these notes/plan). Order 4, 5, 6, 7, 8
(5 needs 4; 6 needs 4+5; 8 needs 5+7). Migration 0018 in task 7.

## Task 1 — #77 (B-170, B-140, B-154): `internal/dhcpevent` tests — branch `fix/77-tight-append-loop`
- [x] `collect` deadline starts when the producer is done (`collectAfter` + producer-done channel);
      `TestServerTightAppendLoop`, `TestServerAppendWhileReplaying` use it (ruling 10).
      Commit `dhcpevent: test deadline waits for the producer, not fsync (fixes #77)`. PR "Fixes #77".
## Task 2 — #96: `deploy/e2e` — branch `fix/96-e2e-helper-mounts`
- [x] Step 1 expects four helper mounts incl. `helper-state` (ruling 12); run
      `TestEndToEndDeploy`. Commit `e2e: helper mount check includes helper-state (fixes #96)`. PR "Fixes #96".
## Task 3 — #97: `internal/leasewatch` — branch `fix/97-edited-while-stopped`
- [x] `edited-while-stopped` rides on every push of the run after the edit (ruling 11); unit test;
      run `TestLeasesEndToEnd`. Commit `leasewatch: keep the edited-while-stopped note for the dhcpd run (fixes #97)`. PR "Fixes #97".
## Task 4 — `internal/dhcpevent` producer (20b)
- [x] Spool epoch file + `Spool.Epoch()`; `ErrSpoolCorrupt`; `ErrCursorCorrupt` + `cursor-corrupt`
      gap; exported `GapEvent`; `inspectTimeout`, per-loop failure stamps, `Follower.Health()`;
      B-141 one gap (rulings 2, 5, 7, 9).
      Commit `dhcpevent: spool epoch, corrupt cursor heals, follower health, one gap per recreate (leg 20)`.
## Task 5 — `internal/dhcpevent` protocol (20b)
- [x] Request `epoch`, hello line, epoch mismatch → `spool-reset`, `Server.Health`, heartbeat
      `stuck`, op `health`; `SubscribeEpoch`, `Probe` (rulings 3, 8).
      Commit `dhcpevent: epoch and health in the events protocol (leg 20)`.
## Task 6 — `cmd/mooring-helper` + `deploy/README.md` (20b)
- [x] Quarantine a corrupt spool + `spool-corrupt` gap; `Server.Health = fol.Health`; healthcheck
      via `Probe`; README §11 troubleshooting rewritten (rulings 6, 8).
      Commit `helper: corrupt spool heals, healthcheck sees the follower (leg 20)`.
## Task 7 — `internal/store` (20b)
- [x] Ent field `epoch`, migration `0018_helper_epoch.sql`, `HelperCursor`, `DhcpEventRecordAt`,
      `DhcpEventHelperCursor`, `DhcpEventCursorSet` (ruling 4).
      Commit `store: helper cursor keeps the spool epoch (leg 20)`.
## Task 8 — `internal/dhcpsub` (20b)
- [x] `SubscribeEpoch`; epoch stored at hello when empty; cursor per event via `cursorFor`
      (rulings 4, 8). Commit `dhcpsub: follow the helper's spool epoch (leg 20)`.
## Task 9 — controller
- [x] 20a: after each task gate green + diff read; check `git remote -v` and `gh auth status`
      (github.com, oraclepython) before each push or `gh` write; push the `fix/` branch, PR
      "Fixes #n", merge (Dan's go 2026-12-18), issues close. After fix/77 merges, mark B-170,
      B-140, B-154 done on a `docs/*` tracking PR (`scripts/check-tracking.py` → `ok`); B-179
      waits for the deploy that ships #97. Then on the leg branch commit the notes and plan only
      (explicit paths, not `.idea/`) before `git rebase origin/main`.
- [x] 20b: read the full diffs of tasks 4–8 (pipeline: helper protocol, cursor, health) —
      verify: hello only when the request has `epoch`; mismatch check skips `""`; `cursorFor`
      moves the cursor only for seq > 0 and for `spool-reset`/`spool-overflow` gaps; quarantine
      only on `errors.Is(err, ErrSpoolCorrupt)`; health computed without a timer; migration
      0018 is a plain added column; `Recorder` satisfied by `*store.SQLite` (build of
      `cmd/mooring-api`).
- [x] Whole-branch sonnet review with `review-package.diff`; fix waves on sonnet.
- [x] Gate green; full e2e `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e -count=1 -timeout 40m`
      all green (#96/#97 now included).
- [ ] Notes §7 results; PR; merge; ns10 upgrade via `mooring-deploy` (data backup first:
      migration 0018; checks in notes §5); tracking (B-139, B-137, B-141, B-179 done; B-135
      done as "Docker or target unreachable"; N1 done) and a new backlog entry
      `docs/01.legs-backlog/B-181-wedged-follower-stream-detection.md`, same layout as B-180,
      title "Wedged follower/stream detection (needs a progress signal without a timer)",
      Status open, Area as B-135 (Deploy and ops), Timeline group N1, Source leg-20 plan review
      (B-135 remainder: a hung stream or deadlocked follower while docker inspect works), plus
      its row in `docs/backlog.md`; checkpoint.
