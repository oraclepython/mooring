# Leg 16b: No status polling in mooring-leases — notes

Status: done. Plan approved by Dan 2026-12-12 ("yes, proceed"). Merged as
PR #65 (main 09f9e43), deployed to ns10 2026-12-12 17:20Z.
Backlog: B-111 (done); review minors B-163, B-164, B-165 (open, N9).
Candidate N3; recorded in `docs/03.legs-done/leg-16b-leases-no-polling.md`.
Dan's rule: events and signals first, a poll only as a configurable
safety net. Plan: `docs/plans/leg-16b-leases-no-polling.md`. Branch
`leg/16b-leases-no-polling` from main d5ea554.

## 1. Scope

B-111: `mooring-leases` still polled. What polled, and what 16b does with it:

`internal/leasewatch` (run by `mooring-leases`) has three timers:

| Timer | Period | Purpose | In 16b |
| --- | --- | --- | --- |
| `StatusPoll` | 10 s, fixed | asks the helper's status socket, to see dhcpd starts, start loops and catch up a read made while dhcpd was not ready | **removed** |
| `SafetyNet` | 300 s, `MOORING_LEASES_SAFETY_NET_S` 30–3600 | catches a missed inotify event; pushes an unchanged file as the heartbeat the API's L-stale finding rests on | **kept** (Dan 2026-12-12) |
| `PushRetry` | 30 s | retry after a failed push | kept (a back-off, not a poll) |

## 2. Decisions

**Dan, 2026-12-12: the API triggers the reads; the safety net stays.**

The API already follows the helper's events and keeps the dhcpd-ready gate
(`internal/dhcpgate`). It tells `mooring-leases` when to read, over the
read-now socket it already uses for `POST /v1/leases/sync`:

- **Gate opens** (any close→open change: dhcpd ready on the deployed
  config, after a deployment, a drift clearing, the events stream
  reconnecting) → read-now.
- **`dhcpd-started` event** → read-now, whatever the gate says (a restart
  without a `dhcpd-died` keeps the gate open, so no change fires).

The nudge runs in the background (the gate calls `OnChange` under its
lock), at most one at a time; a nudge asked for while one runs makes one
more run after it. The reply is discarded. A failure is logged as a
warning once per failure streak; the next success logs that it recovered.
L-stale still reports a dead `mooring-leases`.

`mooring-leases` then:

- reads once at start (as the first poll did) and on inotify, read-now and
  the safety net;
- checks dhcpd's status only inside a read (`sync`), as now: running and
  ready → push; otherwise a preview, pushed by the next read (read-now on
  the next gate opening or `dhcpd-started`, or the safety net);
- drops its own start-loop detection (`LoopWindow`): the gate is the
  authority on dhcpd's health, and a read while dhcpd is ready is correct
  even during a flapping period.

No change to the helper, compose, environment or the OpenAPI document.


- Nudge on every `dhcpd-started`, even when the gate is closed: `sync`
  checks readiness itself, and the event arrives before the gate sees it
  (`dhcpsub` calls `OnEvent` before `Gate.Event`). Cost if wrong: one
  extra file read per dhcpd start.
- No new setting for the nudge: it uses `LeasesWait` (default 10 s) as its
  timeout, like `POST /v1/leases/sync`.

- The watcher's `unpushed` flag went (review minor 4): nothing read it once
  the poll was gone.

## 3. Endpoints

No endpoint, OpenAPI, helper, compose or environment change. New internal
hook: `(*api.Server).LeasesEvent`, wired as part of the events
subscriber's `OnEvent` in `cmd/mooring-api`.

## 4. Progress

Done; see §5.

## 5. Results

- Task 1 (sonnet, `internal/leasewatch`): 3e974b1 removed the status poll,
  `poll()`, `StatusPoll`, `LoopWindow` and the start-loop fields; reads at
  start instead of the first poll. Two tests outside the brief
  (`TestNoPushWhileStopped`, `TestNoEditedNoteWithoutEarlierPush`) relied
  on the poll and now read-now. Controller review found that nothing reset
  `helperErrLogged` any more (every helper outage after the first would
  have been silent); fix round 1, 7a77a60: "dhcpd status available again"
  is logged and the flag reset, with `TestHelperErrorLoggedPerOutage`.
- Task 2 (sonnet, own worktree, `internal/api` + `cmd/mooring-api`):
  db194b5, cherry-picked as 27c375d: `leasesnudge.go` (one in flight, one
  pending, warn once per failure streak), `GateChanged` nudges on open,
  `LeasesEvent` on `dhcpd-started`; six tests in `leasesnudge_test.go`.
- Tasks 1 and 2 ran in parallel and ran only their package checks; the
  controller ran the full gate once on the combined branch: green,
  staticcheck included.
- Sonnet whole-branch review: 0 important, 5 minor. Minors 1 (leases
  design doc still described the start-loop hold) and 4 (unused
  `unpushed`) fixed by the controller in 5a59472; minors 2, 3, 5 deferred
  as B-163, B-164, B-165.
- Deploy (Dan's go, "merge deploy"; README §11): images 09f9e43 (api
  64a9b6362515…, helper a27202d97d44…, leases fa0b9cf417ab…), backup
  `data.bak-d5ea554`, `compose.yml.d5ea554`, `.env.d5ea554`. After: the API
  logged `leases nudge` (cause gate-open, stored) at 17:20:57Z and
  `mooring-leases` `leases pushed` (62) in the same millisecond; validate
  `ok: true`, 0 findings; drift false, gate open.
- Dispatches: sonnet 3 (task 1, task 2, review; task 1's fix round resumed
  the same agent), opus 0. Review-fix rounds: T1: 1, T2: 0. No sonnet
  shortfall (the T1 finding was a brief gap).

## 6. Notes for later legs

- B-163–B-165 (N9): a failed nudge is not retried; a read-now `error` is
  logged at Info; replayed old `dhcpd-started` events cause one extra read.
- Parallel implementers are workable when each runs only its own package
  checks and the controller runs the single full gate (avoids B-154's
  load flake).

## 7. Decision log

1. Design, 2026-12-12, Dan: the API triggers `mooring-leases` reads
   (gate opening, `dhcpd-started`); not a direct subscription to the
   helper's events socket, which shares a volume with the restart socket.
2. Design, 2026-12-12, Dan: keep the 5-min safety net and its heartbeat
   (L-stale rests on it).
3. Plan, 2026-12-12, Claude's call: nudge on every `dhcpd-started` even
   with the gate closed; reuse `LeasesWait` as the timeout; drop the
   watcher's own start-loop detection.
4. Review, 2026-12-12, Claude's call: log each helper outage and its
   recovery (fix round 1); defer minors 2, 3, 5 to the backlog.
5. Plan approved, 2026-12-12, Dan: "yes, proceed". Merge and deploy,
   2026-12-12, Dan: "merge deploy" (09f9e43 on ns10).
