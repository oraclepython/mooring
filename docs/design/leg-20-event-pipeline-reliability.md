# Leg 20: Event pipeline reliability — notes

Status: **done 2026-12-18** (merged: 20a PRs #105, #106, #107; 20b PR #110; deployed to ns10 at 500da1c, migration 0018), on Dan's go of 2026-12-18 (plan N1, N5 and N8 with an opus
planner and an opus reviewer, implement with sonnet, open PRs, merge and deploy).
Item: N1 (B-139, B-137, B-135, B-140, B-154, B-141, B-170 = #77, B-179 = #96 + #97). Plan:
[`../plans/leg-20-event-pipeline-reliability.md`](../plans/leg-20-event-pipeline-reliability.md).
Split: **20a** = the three issue fixes, each on its own `fix/` branch from `main` (Dan's bug
rule), merged first; **20b** = the helper/API pipeline work on `leg/20-event-pipeline-reliability`
(rebased on `main` after 20a). One migration (0018, 20b). No compose or env change.

## 1. Goal

No event the helper saw can be lost without a reported gap (B-139); a damaged helper state heals
itself with a gap instead of crash-looping (B-137); a helper that cannot reach Docker is reported,
not "healthy" (B-135); a recreated dhcpd container gives one gap, not two (B-141); the gate's
test step no longer depends on fsync speed or machine load (#77, B-140, B-154); the two e2e
failures are fixed (#96, #97).

## 2. Findings (main c1fb6b4)

| What | Where | Today |
| --- | --- | --- |
| Spool numbering | `internal/dhcpevent/spool.go:64-140` `OpenSpool`; `last-seq` file `:23`, `:76-85` | a new or recreated spool starts at seq 1; nothing tells two spools apart |
| Resume check | `server.go:233-249` `stream` | a `spool-reset` gap only when `after > sp.Last()`; a new spool that has grown past the API's `after` replays from `after+1` and the new `1..after` are skipped with no gap (**B-139**) |
| Request | `server.go:48-51` `subRequest{Op, After}`, decoded with `DisallowUnknownFields` (`:166-168`); ops `subscribe`, `log` (`:177`) | no epoch field; an unknown field is a bad request |
| Client | `client.go:54-118` `subscribe`; events decoded strictly (`:104-106`); heartbeats skipped (`:101`) | no first line; `connected` fires on the first line or after 1 s of silence |
| API cursor | `internal/store/dhcpevents.go:21-70`; table `event_cursors(id, after, updated_at)` (migration 0011); schema `store/ent/schema/eventcursor.go` | one row `helper`, `after` only; moved to `e.Seq` for every event with seq > 0 |
| Subscriber | `internal/dhcpsub/sub.go:27-31` `Recorder`, `:129-152` `once`, `:154-178` `handle` | reads `after`, calls `SubscribeNotify`; a spool-reset gap (seq 0) leaves the cursor alone until the next spooled event |
| Corrupt cursor | `cursor.go:23-35` `LoadCursor` (JSON error returned); `follow.go:105-109` `Run` returns it | `publish-events` exits, the supervisor restarts it every ≤ 60 s for ever (**B-137**) |
| Corrupt spool | `spool.go` `OpenSpool` errors: bad `last-seq` `:80`, bad segment name `:93`, invalid line in a non-last segment `:105`, damage mid-segment `:165` (`scanSegment`), gap between segments `:119`; `cmd/mooring-helper/modes.go:44-49` returns them | same crash loop (**B-137**); README §11 troubleshooting has manual steps (`deploy/README.md:857-870`) |
| Helper health | `modes.go:86-102` `healthcheck` dials both sockets only; `follow.go:198-213` `inspect` retries for ever with no timeout (`helperproto/docker.go:33-41`: no client timeout) | Docker unreachable or the target gone: helper "healthy", heartbeats flow, the API stays connected and the gate stays open while nothing is watched (**B-135**, a silent failure) |
| Recreated container | `follow.go:316-347` `planLogs` (gap `container-recreated`); `follow.go:349-388` `eventsLoop`, `:426-436` timer branch | with no replayed Docker `start` for the new container the events loop adds a `docker-events` gap for the same period (**B-141**); `TestContainerRecreatedGap` hides it with `ReplayWait = time.Hour` (`follow_test.go:328`) |
| Flaky tests | `server_test.go:67-83` `collect` (fixed 5 s deadline from the subscribe); `:538-553` `TestServerTightAppendLoop` (1000 fsynced appends), `:139-157` `TestServerAppendWhileReplaying` | the 5 s budget includes the producer's fsyncs: 598/1000 at ~8 ms per fsync (#77), 699/1000 in leg 18b's gate (B-140, B-154) |
| #96 | `deploy/e2e/e2e_test.go:657-677` | expects 3 helper mounts; since 15b-1 the helper also mounts `helper-state` at `/var/lib/mooring-helper` (`deploy/compose.yml:51`) |
| #97 | `internal/leasewatch/loop.go:256-270` `notes`, `:272-345` `sync` (the push resets `edited`, `:345`); API: `internal/api/leases.go:132-147` turns the note into finding `L-edited-while-stopped` of that one sync | the note rides on exactly one push. Since leg 16b a dhcpd start brings several pushes within a second (dhcpd's own rewrite of the file, the API's read-now on `dhcpd-started` and on gate open); the second push replaces the finding, so the e2e's 500 ms poll (`deploy/e2e/leases_test.go:253-265`) never sees it — and neither would Dan (silent-failure rule) |

## 3. Rulings (Claude's calls, open to Dan's correction)

1. **Split 20a / 20b; issue fixes on their own branches.** #77 (with B-140/B-154, same test
   and cause), #96 and #97 each get a `fix/<n>-…` branch from `main` and a PR "Fixes #n" (Dan's
   bug rule: never fold a bug fix into a leg branch). They merge first: they make the gate and the
   e2e trustworthy for 20b. 20b (B-139, B-137, B-135, B-141) is one branch, by package. Cost if
   wrong: three small PRs instead of one.
2. **Spool epoch.** Each spool has an epoch: a UUIDv7 string in the file `epoch` in the spool
   directory, created when missing or unparseable (`uuid.Parse` fails), kept across reopen.
   `Spool.Epoch()` returns it. A recreated volume, a quarantined spool (ruling 6) or a lost epoch
   file gives a new epoch. Synthetic key, never derived from content. Cost if wrong: one small
   file.
3. **Epoch in the protocol.** The subscribe request gains an optional `"epoch"` (string). When
   the key is present the server first sends one hello line
   `{"hello":{"epoch":"<spool epoch>","last":N,"stuck":false}}`, then the stream. The server
   treats a non-empty request epoch that differs from the spool's as a reset: the existing
   `spool-reset` gap (`after` = the request's, `first_seq` = oldest, `end` = that event's time or
   now), then a replay from the oldest event. An empty epoch (`""`, an API cursor from before this
   leg) keeps today's rule (`after > Last()` only). Without the key: no hello, today's behaviour
   (old API against the new helper keeps working). Event lines are unchanged. Cost if wrong: a
   duplicate replay, absorbed by the idempotent store.
4. **API cursor = (epoch, after).** Migration 0018 adds `event_cursors.epoch` (text, default
   `''`). The subscriber sends the stored pair; it stores the hello's epoch at once when the
   stored one is `""` (upgrade); every stored event moves the cursor in the same transaction:
   seq > 0 → `(epoch, seq)`; a `spool-reset` or `spool-overflow` gap (seq 0) → `(epoch,
   first_seq − 1)`; any other seq-0 event leaves it. A crash between hello and gap repeats the
   gap at the next connect (over-report, never silent). Why a column and not a second row: it is
   the plain model; the rollback cost (data backup restore) is what every migration leg already
   carries. Cost if wrong: one migration.
5. **Corrupt cursor heals.** `LoadCursor` wraps a JSON error as `ErrCursorCorrupt`. `Follower.Run`
   renames the file to `cursor.json.corrupt` (replacing an older one), logs at Error, starts with
   an empty cursor and reports the first gap with the new reason `cursor-corrupt` (instead of
   `no-cursor`). Read errors other than JSON (permissions, I/O) still end the process (loud).
6. **Corrupt spool heals.** `OpenSpool` wraps its structural errors (bad `last-seq`, bad segment
   name, invalid line in a non-last segment, damage mid-segment, gap between segments) as
   `ErrSpoolCorrupt`. `publish-events` then removes `spool.corrupt`, renames `spool` to
   `spool.corrupt` (one copy kept for diagnosis), logs at Error, opens a fresh spool (new epoch)
   and appends a gap with the new reason `spool-corrupt` (start null, end now). The API then also
   gets its `spool-reset` gap from the epoch change. I/O errors and a second failure still end
   the process. Damage found later while streaming (`readSegment`) stays a logged stream error
   (deferred minor).
7. **Helper health = Docker reachable.** Every `Inspect` in the follower gets a 30 s timeout
   (`inspectTimeout`), so only the two long streams can block (they idle legitimately). The
   follower remembers, per loop (`logs`, `events`), since when `Inspect` has failed without a
   success and the last error; `Follower.Health()` reports `stuck` when one loop has failed for
   ≥ 2 min (`stuckAfter`), with problem `docker inspect of <target> failing since <RFC 3339> (<loop>
   loop): <error>`. Computed on demand from stamps, no timer (no-polling rule). A stream that
   reconnects in a loop while `Inspect` works is logged (Warn) but not "stuck" (no reliable
   signal without a timer). Scope: this detects only "Docker or the target unreachable". A hung
   stream or a deadlocked follower while `Inspect` works stays undetected (it needs a progress
   signal without a timer): backlog B-181, added at this leg's tracking step. Cost if wrong: a
   2 min threshold that is too eager during a long dhcpd container removal (or Docker down)
   (the target missing counts as failing).
8. **Health travels on what already exists.** The events server takes `Health func() Health`:
   the hello and every heartbeat (existing 15 s timer) carry `stuck` (and `problem` when stuck);
   a new op `{"op":"health"}` answers one line `{"health":{"epoch":…,"last":N,"stuck":…}}` and
   closes. `healthcheck` uses that op (`dhcpevent.Probe`, 3 s) besides dialling the status
   socket: stuck or no answer → exit 1 (`docker compose ps` shows unhealthy). The API side:
   `SubscribeEpoch` ends the connection with `events: helper: <problem>` when the hello or a
   heartbeat says stuck, before `connected` — so the gate closes as `events-unavailable`,
   `GET /v1/dhcp-events` shows the problem in `subscriber.last_error`, the API logs it at Warn,
   and the lifecycle's watched clock stops counting. Reconnect back-off grows to 60 s; recovery
   within a minute of Docker coming back. No API, OpenAPI or web change. No self-restart: a
   restart does not fix Docker. Heartbeats go out only while the stream is idle, so a stuck
   state is not pushed while events flow (nothing is lost then; the healthcheck still reports
   it).
9. **One gap for a recreated container.** `eventsLoop` remembers the container id it last
   inspected (starting with the cursor's). When the id changed, the logs loop reports
   `container-recreated` for that period, so the events loop drops its replay start check and
   moves the cursor's event time to the new container's start. The died check is unchanged.
10. **#77: the deadline waits for the producer.** `collect` gains a producer-done channel: the 5 s
    budget starts when the producer has finished appending (closed channel for the tests without
    a producer). Test-only; no production knob for fsync. Same fix for
    `TestServerAppendWhileReplaying`.
11. **#97: the note lasts for the dhcpd run.** The leases service sends `edited-while-stopped`
    with every push of the dhcpd run that followed the edit (same `started_at`), not only the
    first, and drops it at the next run without a fresh edit. Why: the finding describes the
    current run ("this run started from a hand-edited file"), and one-push lifetime is invisible
    since leg 16b's bursts. The API is unchanged. Cost if wrong: the finding shows until the next
    dhcpd restart; if Dan finds that too long, a time limit is a one-line follow-up. If the e2e
    still fails after this, the implementer stops (BLOCKED) with the output — no guessing.
12. **#96: the expected set gains helper-state.** Four mounts, the fourth
    `/var/lib/mooring-helper` = volume `<project>_helper-state`.
13. **Tests, not e2e, for 20b.** B-139/B-137/B-135/B-141 are proven with unit tests on the real
    server, spool and subscriber; the final full e2e run proves the new images together. The
    end-to-end proof of the upgrade path (the API connects with epoch `""`, learns the epoch, no
    spurious gap) is the ns10 post-deploy check in §5. An e2e that recreates the volume would add
    minutes for what the unit tests already show.

## 4. Tasks

| # | Part | Branch | Area | Rulings |
| --- | --- | --- | --- | --- |
| 1 | 20a | `fix/77-tight-append-loop` | `internal/dhcpevent` tests | 10 |
| 2 | 20a | `fix/96-e2e-helper-mounts` | `deploy/e2e` | 12 |
| 3 | 20a | `fix/97-edited-while-stopped` | `internal/leasewatch` | 11 |
| 4 | 20b | leg branch | `internal/dhcpevent` producer: spool epoch, `ErrSpoolCorrupt`, `ErrCursorCorrupt`, `GapEvent`, follower health, B-141 | 2, 5, 7, 9 |
| 5 | 20b | leg branch | `internal/dhcpevent` protocol: epoch request, hello, `health` op, heartbeat `stuck`, `SubscribeEpoch`, `Probe` | 3, 8 |
| 6 | 20b | leg branch | `cmd/mooring-helper` + `deploy/README.md`: spool quarantine, health wiring, healthcheck | 6, 8 |
| 7 | 20b | leg branch | `internal/store`: migration 0018, `HelperCursor` | 4 |
| 8 | 20b | leg branch | `internal/dhcpsub`: `SubscribeEpoch`, cursor rules | 4, 8 |
| 9 | — | — | controller | review, PRs, merge, deploy, tracking, checkpoint |

## 5. Deploy notes

- 20a: #77 and #96 are test-only (done when merged). #97 changes the `mooring-leases` image; it
  ships with 20b's deploy (one ns10 upgrade). If 20b stalls, deploy 20a alone (leases image only
  differs; normal upgrade).
- 20b: all three images (api: migration 0018 and new subscriber; helper: protocol, health,
  self-heal; leases: #97). No compose or `.env` change. Generic upgrade per `deploy/README.md`
  §11 with the **data backup first** (migration 0018).
- Protocol during the upgrade: compose recreates both containers. New API + old helper (a few
  seconds, or a helper-only rollback): the old helper refuses the unknown `epoch` field
  (`bad request`), the API logs Warn and retries with back-off, gate `events-unavailable` — loud,
  heals when the new helper is up. Old API + new helper (API-only rollback): no `epoch` key → no
  hello, unchanged event lines, extra heartbeat keys ignored — works.
- First connect after the upgrade: the stored epoch is `""`, so the old `after` is trusted (no
  gap); the hello's epoch is stored at once.
- Rollback: old images, old `MOORING_VERSION`, restore the data backup (schema 18 is newer than
  the old build: the old API refuses to start without the restore — loud). The old helper ignores
  `spool/epoch`, `spool.corrupt` and `cursor.json.corrupt` in `helper-state`. After restoring a
  pre-leg-20 backup, check `GET /api/v1/dhcp-events?type=gap` against the helper's spool
  (`docker compose exec mooring-helper /mooring-helper events --after 0`).
- Checks after: `docker compose ps` all healthy; `docker compose exec mooring-helper
  /mooring-helper healthcheck; echo $?` → 0; `GET /api/v1/dhcp-events?limit=5` → `subscriber.connected`
  true; restart the API container, then `GET /api/v1/dhcp-events?type=gap&limit=5` shows no new
  `spool-reset` gap (the epoch was learned); no WARN/ERROR in the logs besides the restart.
- Behaviour change for Dan: when Docker or the dhcpd container is unreachable for 2 min (container
  removal, or Docker down) the gate
  now closes as `events-unavailable` with the reason in `subscriber.last_error` (it stayed open
  before). New gap reasons `cursor-corrupt`, `spool-corrupt`.

## 6. Open questions for Dan

- None. Notes: ruling 11 keeps `L-edited-while-stopped` visible until the next dhcpd restart;
  ruling 7's 2-minute threshold also fires during a dhcpd container removal (or Docker down) longer than
  2 min (reported as `events-unavailable`).

## 7. Results

- **20a** (merged 2026-12-18): #77 → PR #105 (test-only; B-170, B-140, B-154 done), #96 → PR #106
  (test-only), #97 → PR #107 (`internal/leasewatch` `editedRun`). B-179 is done once #97 runs on ns10.
- **20b** commits (on main 4e34607): dhcpevent producer (epoch, corrupt cursor heals, follower
  health, one gap per recreate), protocol (epoch request, hello, spool-reset on mismatch, health op,
  stuck in heartbeats, `SubscribeEpoch`, `Probe`), helper (spool quarantine + `spool-corrupt` gap,
  health wired, healthcheck via `Probe` within 4 s, README), store (migration 0018 `epoch`,
  `HelperCursor`, `DhcpEventRecordAt`), dhcpsub (epoch learned at hello, `cursorFor`), and fix
  round 1 (05fbbf8).
- Gate green after every task (controller runs). Full e2e **all green** on the rebased branch
  (first full green since #96/#97). `TestContainerRecreatedOneGap` confirmed red without the
  B-141 change.
- Plan review (opus): approve with fixes, 3 important + 9 minor, all applied before building.
  Whole-branch review (sonnet): 0 critical, 0 important, 4 minor — fixed in round 1: M2 an
  emptied spool (segments and `last-seq` deleted, `epoch` kept) reused its epoch, so events could
  be skipped silently → an empty spool always gets a new epoch (`TestSpoolEpochNewWhenEmptied`);
  M1 the recreate replay starts 1 s before `StartedAt`. Deferred: M3 a crash between the
  quarantine rename and the `spool-corrupt` gap leaves no helper-side gap (very narrow; the epoch
  change still gives a `spool-reset` except on the first connect after the upgrade); M4 the
  `health` op is answered `busy` at `maxEventConns`, so the healthcheck reports unhealthy then.
- Behaviour notes for Dan: `L-edited-while-stopped` now stays visible until the next dhcpd
  restart; a removed dhcpd container (or Docker down) for over 2 min makes the helper unhealthy
  and the gate `events-unavailable`; an empty spool gets a new epoch on each start (the API then
  logs a harmless `spool-reset` gap).
- Dispatches: opus 3 (planner, reviewer, planner fix round), sonnet 10 (8 implementers, 1 review,
  1 fix-round resume); fix rounds 1 (task 4).

## 8. Notes for later legs

- B-181: helper health beyond Docker reachability (a hung stream or deadlocked follower while `Inspect` works stays undetected).
- B-182: deferred minors M3 and M4 of the whole-branch review.
- An empty spool gets a new epoch on each start; the API then logs a harmless `spool-reset` gap.
- The old remote branch `leg/20-event-pipeline-reliability` holds only the plan commit; the work was merged via `leg/20b-event-pipeline`.


## 9. Decision log

1. §3 ruling 1, 2026-12-18, Claude's call: Split 20a/20b; the issue fixes #77, #96, #97 on their own `fix/` branches, merged first
2. §3 ruling 2, 2026-12-18, Claude's call: Spool epoch: UUIDv7 in an `epoch` file, new on a recreated, quarantined or lost spool
3. §3 ruling 3, 2026-12-18, Claude's call: Epoch in the protocol: optional request `epoch`, hello line, `spool-reset` on mismatch
4. §3 ruling 4, 2026-12-18, Claude's call: API cursor is (epoch, after): migration 0018, moved in the same transaction as each stored event
5. §3 ruling 5, 2026-12-18, Claude's call: A corrupt cursor is renamed to `cursor.json.corrupt` and reported as gap `cursor-corrupt`
6. §3 ruling 6, 2026-12-18, Claude's call: A corrupt spool is quarantined to `spool.corrupt` and reported as gap `spool-corrupt`
7. §3 ruling 7, 2026-12-18, Claude's call: Helper health = Docker reachable: `Inspect` timeout 30 s, stuck after 2 min, computed on demand (no timer)
8. §3 ruling 8, 2026-12-18, Claude's call: Health travels on the hello, heartbeats and a new `health` op; healthcheck uses it; the API closes the gate as `events-unavailable`
9. §3 ruling 9, 2026-12-18, Claude's call: One `container-recreated` gap for a recreated container
10. §3 ruling 10, 2026-12-18, Claude's call: #77: the test deadline starts when the producer has finished appending
11. §3 ruling 11, 2026-12-18, Claude's call: #97: `edited-while-stopped` lasts for the whole dhcpd run
12. §3 ruling 12, 2026-12-18, Claude's call: #96: the expected mount set gains `helper-state`
13. §3 ruling 13, 2026-12-18, Claude's call: Unit tests, not e2e, for 20b; upgrade path proven by the ns10 post-deploy check
14. 2026-12-18, Claude's call: Plan review fixes applied (opus reviewer)
15. 2026-12-18, Claude's call: Fix round 1: emptied spool gets a new epoch; recreate replay starts 1 s early
