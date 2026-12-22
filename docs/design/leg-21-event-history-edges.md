# Leg 21: Event and history edges — notes

Status: **done 2026-12-22**, all four parts merged and on ns10 (d3ce080). Planned 2026-12-18 on Dan's go of 2026-12-18 (plan N1, N5 and N8 with an opus
planner and an opus reviewer, implement with sonnet, open PRs, merge and deploy).
Item: N5 (B-142, B-143, B-144, B-145, B-146, B-147, B-148, B-149, B-150, B-151, B-132, B-133,
B-134, B-136, B-138, B-181, B-182). Plan:
[`../plans/leg-21-event-history-edges.md`](../plans/leg-21-event-history-edges.md).
Split: **21a** = two bug fixes, each on its own `fix/` branch from `main` (Dan's bug rule),
merged first; **21b** = change-history edges on `leg/21-event-history-edges` (one migration,
0019); **21c** = event-pipeline edges on `leg/21c-event-edges`, branched from `main` after 21b
merged; **21d** (web and test minors) is built right after 21c, its briefs written after 21c's review (ruling 22).
No compose or env change.

## 1. Goal

A MAC typed in capitals finds its events (B-146); a dhcpd running longer than the event
retention keeps its `loaded_at` (B-142); the change history says when it is incomplete instead
of only logging (B-150) and says when a restore leaves comments behind (B-149); the helper's
spool heals from damage found while streaming, a quarantine interrupted by a crash, and a failed
rollover (B-182, B-133); the health probe is answered under load (B-182); a store that keeps
failing no longer opens the gate on every retry (B-145); smaller event and gate edges (B-132,
B-134, B-142, B-143, B-144, B-151).

## 2. Findings (main 053f780, after legs 19 and 20)

| Item | Where | Today |
| --- | --- | --- |
| B-146 | `internal/api/dhcpevents.go:107` (`MAC: qv.Get("mac")`); `internal/store/dhcpevents.go:133` (exact `dhcpevent.MAC`); parser lower-cases (`internal/dhcpevent/event.go:151`); web live filter `web/src/lib/stores/events.ts:127` (`e.mac !== f.mac`) | a MAC typed in capitals finds nothing, in the list and in the live rows. **Bug.** |
| B-142 retention | `internal/store/dhcpevents.go:215` `DhcpEventsPrune` deletes every event older than the cut; `internal/api/dhcpevents.go:214` `dhcpdLoadedAt` reads the newest `dhcpd-started` at/after the container start; `internal/api/dhcpdload.go:51` `stale` needs `loaded` | a dhcpd running longer than `lease_history_days` (90) loses its only `dhcpd-started`: `loaded_at` empty, `stale` can never show (a hand-edit not loaded stays silent). **Bug** (silent-failure rule). |
| B-142 rest | `internal/store/dhcpevents.go:72` `SetReceivedAt(time.Now())` ignores the caller; seq is `field.Uint64` (`ent/schema/dhcpevent.go:28`) on SQLite int64; `internal/dhcpsub/sub.go:172` stores a zero `Time` as is; `store.go:246` `BeforeID` used only with `BeforeTime` (undocumented) | edges |
| B-143 | `internal/dhcpsub/sub.go:129-140` `connected` fires at the hello since leg 20 (basis = hello, before any replayed line) → **item 1 already done in leg 20**; `cmd/mooring-api/main.go:777-788` `LastDeployment` loads all deployments per check; `internal/dhcpgate/gate.go:155` `check` has no overall bound; SSE `dhcpd` is published on gate change and deploy only (`internal/api/deployments.go:175`, `dhcpevents.go:64`), not when a `dhcpd-started` changes `loaded_at` | edges |
| B-144 | `internal/dhcpsub/sub.go:87` `Warn("helper events: disconnected", "err", err)` has no `retry_in` | the rest are test gaps (21d) |
| B-145 | `sub.go:129-140`: `Gate.Connected` at every hello, before any store write; `gate.go:176-177` `!Running \|\| !Ready` → `not-running` | while the store fails, each retry opens the gate briefly; a starting dhcpd reads "not running" |
| B-149 | `internal/api/history.go:153` `restoreWritable` has no `comments` (15c R13); `:274-276` a comments-only change answers "already has these values" | comments vanish from a restore with no word |
| B-150 | `cmd/mooring-api/main.go:678-688` backfill failure → ERROR log only; `internal/api/history_record.go:106-113` backfill only while the history is empty (a live entry ends the retries); `internal/draft/history.go:81-98` a failing hook → ERROR log + deployment problem line; crash between `DeploymentUpdate` (`internal/draft/deploy.go:257`) and the hook (`:265`) → nothing | the history page and API never say the history is incomplete. Silent-failure rule. |
| B-151 | `internal/store/history.go:85` `q` LIKE on the `ips` JSON text (matches `"`, `,`, `[`); `history_record.go:161` window `days×24h`; history prune only in `pruneAll` at start (`internal/api/leases.go:558-566`); no hint while the backfill runs | edges |
| B-133 | `internal/dhcpevent/spool.go:266-286` `rollover`: a failed `syncDir` leaves the new file, `cur` nil → every later Append fails `O_EXCL` until restart; `:122-125` torn tail cut with no log; `After`/`Notify` docs | edges |
| B-182.1 | `cmd/mooring-helper/modes.go:39-66` `openSpool`: crash after the rename, before the gap append → next start opens an empty spool, no `spool-corrupt` gap | narrow |
| B-182.2 | `internal/dhcpevent/server.go:119-129` over `maxEventConns` (8) every connection gets `busy` before its request is read | the healthcheck (`op":"health"`) reports unhealthy under load |
| B-182.3 | `spool.go:334-361` `readSegment` returns a plain error for a damaged line; `server.go:213-224` logs it per connection | logged on every reconnect, never healed |
| B-182.4 | `internal/api/leasesnudge.go:52-60`; gate-open nudge at start runs before `mooring-leases` listens → WARN on each upgrade | noise |
| B-132 | `event.go:85` `ipRE` accepts octets > 255; `:102`, `:119` `in-addr.arpa` lower case only; `:86` 6-byte MACs only | edges |
| B-134 | `internal/dhcpevent/follow.go:540-552` inspect-built die (`ID(FinishedAt, …)`), `:576-590` streamed die (`ID(e.Time, …)`): different ids → a late Docker die reports the death twice | over-report |
| B-136 | `internal/dhcpevent/server_test.go:289` `TestServerSilentClose` exists → **item 2 already covered**; e2e "helper unhealthy", baseline-race test, idle wording remain (21d) | |
| B-181 | leg 20 ruling 7: only "Docker/target unreachable" is detected | needs a design choice (open question 4) |

## 3. Rulings (Claude's calls, open to Dan's correction)

1. **Split 21a / 21b / 21c.** B-146 and the B-142 retention item are bugs with user impact:
   each gets a GitHub issue (created by the controller, example values only) and a
   `fix/<n>-…` branch from `origin/main`, PR "Fixes #n", merged first. 21b (history, migration
   0019) and 21c (event pipeline) are separate branches so each ships alone; 21c branches from
   `main` after 21b merged (both touch `internal/store`). Ship order 21a → 21b → 21c → 21d. B-133 (rollover) and B-145 are not
   handled as bugs with issues: both are latent, never seen on ns10, and loud when they happen.
   Cost if wrong: one extra PR.
2. **B-146: the API lower-cases and trims `mac`.** `strings.ToLower(strings.TrimSpace(…))` on
   the query; the web store lower-cases its query and compares lower-cased in the live filter.
   No format validation (a malformed MAC matches nothing, as today). Cost: none.
3. **B-142: retention keeps the newest `dhcpd-started`.** `DhcpEventsPrune` never deletes the
   newest event of type `dhcpd-started` (by time, then id), whatever its age; everything else as
   before. Why: `loaded_at` and `stale` depend on it for the whole dhcpd run. Cost: one row.
4. **B-150: gaps are recorded, not reconstructed.** New table `history_gaps` (migration 0019):
   `id` (UUIDv7, synthetic), `time`, `kind` (`backfill-failed`, `hook-failed`, `not-recorded`),
   `deployment_id`, `revision_id`, `detail` (masked, ≤ 512 bytes). Pruned with the entries
   (same cut). No dismissal (open question 3). Why not a catch-up: rebuilding a missed step
   needs the previous applied model and actor, which only the hook had; a flag is honest and
   small. Cost if wrong: a later catch-up can still use the gap rows as its work list.
5. **B-150 writers.** (a) The OnApplied history hook is wrapped: an error or panic writes a
   `hook-failed` gap (deployment and revision ids) and is still returned (the problem line
   stays). (b) A backfill that fails (not by shutdown) writes `backfill-failed`. (c) At start,
   before serving, when the history is not empty: every applied deployment that finished after
   the newest entry and every reconcile revision created after it, with no entry of its own and
   no gap yet, gets a `not-recorded` gap (once). A deployment or reconcile with no semantic change
   (zero entries) gets a false `not-recorded` band that stays for up to 180 days (the history
   retention): an accepted over-report, never silent. The check runs at start before the
   lifecycle engine starts, so it cannot race an automatic deployment.
6. **B-150/B-151 exposure.** `GET /v1/history` gains `gaps` (the 50 newest, newest first) and
   `backfilling` (true from the backfill decision until it ends). The web history list shows a
   warning band with the gaps (deployment linked) and a status line while backfilling.
7. **B-149: say so.** The restore answer gains `not_restored: ["comments"]` when the entry's
   before-snapshot has comments (deleted) or comments that differ from the current host
   (changed). A change that differs only in comments is refused 422 `restore_unsupported`:
   "only the comments differ, and a restore does not bring comments back; edit them under
   Comments". The web adds "Its comments are not restored: add them again under Comments."
   Full comment restore = open question 2. Cost: none.
8. **B-151 minors.** `q` skips the `ips` column when it holds any of `"[],`; the backfill
   window uses `cutoff.AddDate(0, 0, -days)`; the history prune also runs on the audit sweep
   tick (an existing timer, no new one). Accepted, closed: the restore's delegated body skips
   `MaxBody` (server-built from a stored, bounded snapshot).
9. **B-133.** `rollover` removes the half-created segment when `syncDir` fails (the next Append
   retries cleanly); `SpoolOptions.Log` (nil = `slog.Default()`) gets a Warn when a damaged final
   line is cut at open; `After` and `Notify` docs say what they do.
10. **B-182.3: damage found while streaming heals by restart.** `readSegment` wraps an invalid
    line and a segment shorter than its count as `ErrSpoolCorrupt`; the first such error marks
    the spool damaged (`Spool.Damaged()` channel closed once, `DamageErr()`, one Error log).
    `publish-events` waits on that channel (an event, no polling), cancels, waits for the
    follower and the server to stop, closes the spool and quarantines it itself (moves `spool`
    to `spool.corrupt` via the shared `quarantineSpool`, the rename code moved out of
    `openSpool`), then returns an error. The supervisor restarts it; `openSpool` finds an empty
    spool beside `spool.corrupt` and appends the `spool-corrupt` gap with a new epoch (ruling
    11); the API gets its `spool-reset`. Why not rely on the reopen: damage on the last line of
    the last segment is cut as a torn tail at open, losing the event without a gap. Cost if
    wrong: one extra restart.
11. **B-182.1: an interrupted quarantine resumes.** When `OpenSpool` succeeds with `Last() == 0`
    and `spool.corrupt` exists, `openSpool` logs Warn and appends the `spool-corrupt` gap (also the normal second half of
    ruling 10).
    Over-reports only if someone empties a spool by hand while an old copy remains.
12. **B-182.2: health passes the cap.** Over `maxEventConns` the server reads the request for up
    to `overCapWait` (1 s): `{"op":"health"}` is answered as usual; anything else, or nothing,
    gets `busy`. Cost: a busy answer up to 1 s later for a silent client.
13. **B-132.** An IP that is not a valid IPv4 address is dropped from the event (the event
    stays); `in-addr.arpa` matches in any case. Accepted, closed: hardware other than 6 bytes
    (Ethernet only on ns10). The MDL prefix shape and an embedded newline in a client hostname
    need evidence from the pinned dhcpd: 21d probe.
14. **B-134: a late streamed die is dropped** when the follower already appended an
    inspect-built die for the same container id within 2 s (`lateDieWindow`) and, when the
    streamed die has an exit code, the same exit code. The first drop clears the remembered die:
    at most one streamed die is dropped per inspect-built one. Accepted, closed:
    the real-Docker test skips on a daemon stall (logged).
15. **B-142 rest.** The store keeps the caller's `ReceivedAt` (now when zero); a seq or cursor
    above `math.MaxInt64` is refused with an error; the subscriber replaces a zero event time with
    the receive time and logs Warn; `DhcpEventQuery.BeforeID` documented as used only with
    `BeforeTime`.
16. **B-143.** New store query `DeploymentLatestApplied` replaces the table scan; `Gate.check`
    runs under a 10 s bound (`checkTimeout`; a stall reads as `unknown`); a stored
    `dhcpd-started` publishes SSE `dhcpd`. Item 1 done in leg 20. Accepted, closed: gate's
    OnDeployEnd before the drift check (self-corrects). Kept for 21d: slow SSE clients evicted by
    live event volume.
17. **B-145.** After a store failure the subscriber opens the gate only once a store write
    succeeds (a cursor write at the hello, else the next stored event); `Status.LastError` says
    `store: …` meanwhile. New gate reason `not-ready` (running, start marker not yet seen); web
    label "dhcpd is running but has not reported ready". Accepted, closed: the ctime case (15b).
18. **B-182.4.** A nudge that finds the leases socket missing or refusing logs Info "leases nudge
    skipped: mooring-leases is not listening (it reads at its own start)", not Warn, and does not
    start a failure streak. A dead `mooring-leases` is still reported by `L-stale`.
19. **B-144.** The disconnect Warn gains `retry_in`.
20. **B-181 is not built.** Every candidate signal needs either a new timer or a periodic Docker
    query; the least bad (proposal, open question 4): on each health op (Docker's healthcheck
    tick, which exists already) ask Docker for log lines since the follower's last line time
    (non-following, bounded) and report `stuck` when Docker has lines the follower has not seen
    for 60 s. Dan decides because it is a periodic Docker query.
21. **Tests, not e2e, per task**; the full e2e runs once per part before its PR. One
    controller verify per task as in leg 20.
22. **21d is built right after 21c** (Claude's call, covered by Dan's go for N5): B-147,
    B-148, the B-144/B-136/B-151 test gaps, the B-132 probe and B-143's SSE eviction. Its
    briefs are written after 21c's review. N5 closes after 21d.
23. **B-143, slow SSE clients (21d): a live event is skipped, not the client dropped.** `dhcp-event`
    becomes a lossy hub event: it is skipped once a client is 192 events behind; the other 64
    places of the buffer stay free for normal events (a deployment's result, the gate). A client
    that missed any is owed one SSE event `dhcp-events-missed` with `{}`, written as soon as its
    buffer has drained; the web then rebuilds the events list from its first page (no hole; "load
    more" goes on from there) and re-reads the DDNS failures. No timer. Accepted: the DDNS band
    counts at most the newest 100 failures of one burst. Cost if wrong: one extra read.
24. **B-147, restart (21d): its own gate reason.** The gate reason of a restart is `restarting`
    (new value in the OpenAPI enum), not `deploying`; the start and end hooks get the kind
    (`deployment` or `restart`). The one-at-a-time flag stays shared: 409 `deployment_running`
    as before. The drift check after a restart resolves an open drift as `edit-back` (a restart
    writes no file). The HTTP audit row already names `/v1/dhcpd/restart`. Cost: one enum value.
25. **B-132 probe (21d, 2026-12-22, pinned dhcpd 4.4.3-P1).** The `<file>(<line>): ` prefix is
    confirmed (`%s(%d): ` in the binary, file names bare: `ddns.c`). In DHCP lines dhcpd replaces a
    client name with unprintable bytes by `Hostname Unsuitable for Printing`: the event then
    has no name. In DDNS lines it does **not**: with a DDNS name built from the client's own
    host-name, a newline in it splits `Unable to add forward map from …`, and the client can
    forge any whole line (a start marker, a DHCPACK). ns10 names every client itself
    (`ddns-hostname`, `deny client-updates`; leg 15a), so its lines carry no client bytes. The parser
    cannot tell a forged line from a real one; the choice of defence is Dan's: B-187.
26. **B-186 (21d):** the back-off bounds become fields of the subscriber.
27. **Accepted, closed (21d):** `serve`'s defer order has no test seam (B-144: a seam for the test
    alone is not worth it, e2e stops the container in every run); the idle wording of `events`
    is what leg 15b's notes describe (B-136).
28. **21d is built in parallel:** tasks 14, 15 and 16 touch separate code, each in its own worktree
    with focused tests; the controller joins them and runs one full gate and e2e on the result.

## 4. Tasks

| # | Part | Branch | Area | Rulings | Items |
| --- | --- | --- | --- | --- | --- |
| 1 | 21a | `fix/<n>-events-mac-case` | `internal/api` + `web` store | 2 | B-146 |
| 2 | 21a | `fix/<n>-keep-dhcpd-started` | `internal/store` | 3 | B-142 (retention) |
| 3 | 21b | leg branch | `internal/store`: migration 0019 `history_gaps`, gap methods, `RevisionID` filter, `q` fix | 4, 8 | B-150, B-151 |
| 4 | 21b | leg branch | `internal/api` + `cmd/mooring-api`: gap writers, start-up check, `gaps`/`backfilling`, OpenAPI | 5, 6 | B-150, B-151 |
| 5 | 21b | leg branch | `internal/api`: restore `not_restored`, backfill window, prune on sweep, OpenAPI | 7, 8 | B-149, B-151 |
| 6 | 21b | leg branch | `web` HistoryList: gaps band, backfilling, comments notice | 6, 7 | B-150, B-149, B-151 |
| 7 | 21c | `leg/21c-event-edges` | `internal/dhcpevent` spool + server | 9, 10, 12 | B-133, B-182.2, B-182.3 |
| 8 | 21c | same | `internal/dhcpevent` parser + follower | 13, 14 | B-132, B-134 |
| 9 | 21c | same | `cmd/mooring-helper` + `deploy/README.md` | 10, 11 | B-182.1, B-182.3, B-133 |
| 10 | 21c | same | `internal/store` | 15, 16 | B-142, B-143 |
| 11 | 21c | same | `internal/dhcpsub` | 15, 17, 19 | B-142, B-145, B-144 |
| 12 | 21c | same | `internal/dhcpgate` + `internal/api` + `cmd/mooring-api` + web label | 16, 17, 18 | B-143, B-145, B-182.4 |
| 13 | — | — | controller | | review, PRs, merge, deploy, tracking |
| 14 | 21d | `leg/21d-web-test-minors` | `internal/events` + `internal/dhcpsub` + SSE + web | 23, 26 | B-143, B-186 |
| 15 | 21d | same | `internal/draft` + `internal/dhcpgate` + wiring + web label | 24 | B-147, B-148, B-151 (hook tests) |
| 16 | 21d | same | `internal/dhcpevent` + API tests + e2e | 25 | B-132, B-136, B-144, B-148 (e2e), B-151 (backfill tests) |

### Progress (2026-12-22)

| Task | State |
| --- | --- |
| 1–2 (21a) | done, PRs #115, #116 (issues #113, #114) |
| 3–6 (21b) | done, PR #117 (review fixes 0553913), deployed ns10 e99c822 |
| 7–12 (21c) | done, PR #147 (review fixes 28acdad), deployed ns10 0be8c81 |
| 14–16 (21d) | done, PR #150 (review fixes a35e94e, 2df3fd1), deployed ns10 d3ce080 |

Gate on this laptop: the `internal/api` tests take ~9 min, so run
`GOFLAGS=-timeout=40m scripts/gate.sh` (Go's default 10 min timeout is too close).

## 5. Deploy notes

- 21a: both fixes change the API image only (B-146 also the web, served by the API). They ship
  with 21b's deploy; if 21b stalls, deploy 21a alone (normal upgrade, no migration).
- 21b: API image (migration **0019** `history_gaps`, web). Generic upgrade per
  `deploy/README.md` §11 with the **data backup first**. No compose or `.env` change.
- 21c: helper and API images, no migration, no compose or env change. Protocol stays
  compatible both ways (over-cap health is server-side only; no new fields).
- One ns10 upgrade after 21c if 21b and 21c merge the same day (data backup first, for 0019);
  otherwise one after 21b and one after 21c.
- Rollback: old images and `MOORING_VERSION`; after 21b restore the data backup: without it
  the old API refuses to start on it (schema version 19 is newer than this build, a loud error). The old helper
  reads the same spool files (no new files).
- Checks after: `docker compose ps` all healthy; `GET /api/v1/history?limit=1` → `gaps` `[]`
  (or the real gaps) and `backfilling` false; `GET /api/v1/dhcp-events?mac=<a known client's MAC
  in capitals>&limit=1` → that client's rows; `docker compose exec mooring-helper /mooring-helper
  healthcheck; echo $?` → 0; API log has no WARN `leases nudge failed` from the upgrade itself.
- Behaviour changes for Dan: gate reason `not-ready` while dhcpd starts; a history band when
  the history may be incomplete (a deployment with no semantic change can show a false
  `not-recorded` band for up to 180 days: accepted over-report); restore answers say when comments are not restored; a
  damaged spool found while streaming makes the publisher restart and quarantine it.

## 6. Open questions for Dan (left out of the build)

1. **B-138**: should `DHCPNAK` and `uid lease … is duplicate` lines become events? They are
   frequent on ns10 (volume in the events table and SSE).

Dan's answers (2026-12-18): **2. B-149** — "comment notice is enough": no comment restore, the
`not_restored` notice (ruling 7) stands. **3. B-150** — "gaps age out": not dismissable, pruned
with the history (ruling 4) stands. **4. B-181** — "keep B-181 open": ruling 20 stands, no
periodic Docker query. **1. B-138** — "no NAK events, close B-138": dropped, no events for DHCPNAK
or uid-duplicate lines.

## 7. Results

**21a** (merged 2026-12-18): #113 MAC filter any case (PR #115), #114 retention keeps the newest
`dhcpd-started` (PR #116).

**21b** (tasks 3–6, commits 5927a5b, 3d19395, 7903071, 174e70b, review fixes 0553913): migration
0019 `history_gaps`; hook-failed, backfill-failed and not-recorded gaps; `gaps`/`backfilling` in
`GET /v1/history`; restore `not_restored` and the comments-only 422; history prune on the audit
sweep; the web gaps band, backfilling note and comments notice. Whole-21b review (sonnet): 6
minor; M1, M4, M5, M6 fixed. Accepted: **M2** a gap that cannot be written is logged at ERROR
only (a hook-failed deployment still shows its problem line; backfill-failed and not-recorded
are found again at the next start); **M3** `HistoryCheckUnrecorded` stops at the first store
error (ERROR logged) and runs again at the next start. Full e2e green (933 s).

**21c** (tasks 7–12, commits 18c6f57, 34c0a05, 30d0d83, 061b952, 03a953d, 7cac560; PR #147, merged and
deployed 2026-12-22): rulings 9–19 as written. Controller fixes: 50c59dc (the publisher asks the spool for damage when it
stops, so damage found during a shutdown is quarantined too), 94322ee (the int64 test pins the store's own error).
Whole-21c review (sonnet): 5 minor, all fixed in 28acdad: a failed first epoch write keeps the gate closed; `last_error` is
cleared on recovery; a later start ends the late-die memory, so a second real death is kept; the follower's error is logged
beside spool damage; the log wording of a new spool beside `spool.corrupt`. Accepted: the subscriber's write probe is a cursor
write only (same database file as the events). Full e2e green at 7cac560 (977 s), the pipeline e2e again at 28acdad.
ns10: healthy, drift false, gate open, no gaps, no WARN or ERROR; the start-up nudge now logs Info. dhcpd was not restarted.

**21d** (tasks 14–16, commits 8f6d4ad, 570e4d2, eb437e4; PR #150, merged and deployed 2026-12-22): rulings 23–28.
The whole-21d review (sonnet) said not ready, twice; the gate had been green each time. Fixed in a35e94e: a restart passed
the hook reason `restart` to `DriftResolve`, which refuses it, so a file put back during a restart left its drift open and
could leave the gate closed (the brief had wrongly said driftwatch needs no change); the re-read of the events list could leave a
hole without a notice; a full buffer still dropped the client at the next normal event. Fixed in 2df3fd1: four timing cases of
the list re-read beside a filter load, "Load more" or a live event. Third look: ready. Each fix had a test seen red first.
Gate checks green at a35e94e (run in parallel parts); after 2df3fd1, which touches two web files only, the web tests, check and
build again. Full e2e at a35e94e: all green but the two browser tests, which could not start (no `node_modules` in the
worktree); both green at 2df3fd1, with the event and restart e2e.
ns10: healthy, drift false, gate open, no gaps, latest deployment unchanged, no WARN or ERROR. dhcpd was not restarted.

## 8. Notes for later legs

- A browser e2e in a fresh worktree needs `npm ci` in `web/` first.
- `resolved_by` of a drift event is an enum (`reconcile`, `deployment`, `edit-back`): a new hook reason needs a mapping.
- Lossy hub events may fill 192 of a client's 256 buffer places. A new high-volume event should be `Lossy`, with a `Missed`
  notice if the client must re-read something.
- Open: B-187 (forged log lines, issue #149: Dan chooses the defence) and B-181 (wedged follower).
