# Leg 15b: event generator — notes

Status: Dan, 2026-12-10: "split as you proposed, code each split with sonnet
and code-review its work". Design: `docs/design/2026-12-08-dns-lifecycle-design.md`
§4 (event generator), §9 item 2, §11, §13. Three parts, each its own branch,
PR and deploy (Dan's go for each merge and every ns10 step):

| Part | Branch | Area |
| --- | --- | --- |
| 15b-1 | `leg/15b1-helper-events` from main 8c9dac4 | helper: modes, follower, cursor, gap, event types, spool, events socket, health; image, compose, README |
| 15b-2 | `leg/15b2-api-events` (stacked on 15b-1) | API: subscriber, event store + retention, SSE, dhcpd-ready gate + stored queue, `GET /v1/drift` reads the gate (B-123), OpenAPI |
| 15b-3 | `leg/15b3-web-events` (stacked on 15b-2) | web: events view, live DDNS failures (B-051), restart button (B-124), ranges panel refresh (B-121); B-116, B-125 |

Plans: `docs/plans/leg-15b1-helper-events.md`, `docs/plans/leg-15b2-api-events.md`, `docs/plans/leg-15b3-web-events.md`.

15b-1 built 2026-12-10 on `leg/15b1-helper-events` (b757915..a2101fd), task
reviews and the whole-branch review clean; awaits PR, merge and the ns10
upgrade (README §11 "Upgrade to leg 15b-1"), each with Dan's go.
Subagents: sonnet 12 dispatches plus fix-round resumes, opus 0. No sonnet shortfall.

## 1. Scope (15b-1)

`mooring-helper` gets modes (`serve`, `publish-events`, `run`,
`healthcheck`, `version`); `publish-events` follows the isc-dhcpd container
log and Docker's container events, turns matching lines into events, keeps a
cursor, publishes an explicit `gap` when it cannot resume, spools events on
disk and serves them on a new events socket. Nothing in the API consumes the
socket yet (15b-2).

## 2. Rulings (Claude's calls, design §11 "left to the builder")

- 15b-1: **Channel direction: the API subscribes.** The helper serves
  `/run/mooring/events.sock` in the existing `helper-run` volume (the API
  mounts it read-only; connecting needs no write). The API connects and sends
  `{"op":"subscribe","after":<seq>}`; the helper replays spooled events with
  a larger `seq`, then streams new ones. The API's stored `after` is the ack.
  Why: the helper already serves sockets to the API; no API address, port or
  token in the helper; "undelivered events are buffered and re-sent" falls
  out of the spool. Cost if wrong: the channel moves later, the event shape
  stays.
- 15b-2: **Not `helper.sock`.** A long stream must not hold one of helper.sock's
  8 connections or meet its one-request lock; events get their own socket and
  listener in the `publish-events` process.
- 15b-3: **Spool** = append-only JSON-lines segment files in a new named
  volume `helper-state` at `/var/lib/mooring-helper` (helper only). Kept: the
  newest 7 days and at most 100 000 events. A subscriber whose `after` is older
  than the spool's oldest event gets a `gap` event first (reason
  `spool-overflow`). The API's own retention (= lease history, design §13
  #14) is separate.
- 15b-4: **Cursor** = `cursor.json` in the same volume, written atomically
  (temp + rename): container id, last log timestamp, hash of the last line,
  last Docker event time.
- 15b-5: **Resume rule.** On start the publisher reads the log from the
  cursor time. Continuity is proven when the container id is unchanged and
  Docker returns the cursor's own line (same time and hash) or an earlier one;
  then no gap. Otherwise one `gap` event `{start: cursor time, end: time of
  the first line read (or now)}`, reason `container-recreated`,
  `log-rotated` or `no-cursor`. A resumed restart is not a gap (the design's
  "a restart is itself a gap" holds when it cannot resume). A lost Docker
  event stream (reconnect) is a gap too, reason `docker-events`.
- 15b-6: **Event id** = `<source time RFC 3339 nano>-<first 16 hex of
  sha256(raw line)>`; `seq` is the spool's own monotonic counter (ordering,
  ack). The consumer is idempotent on `id`.
- 15b-7: **Lines are masked** (`helperproto.Mask`) before they enter an event;
  events carry the line (≤ 512 bytes, cut marker as `ddns-log`).
- 15b-8: **`run`** starts `serve` and `publish-events` as child processes of
  the same binary, restarts a failed child with back-off 1 s doubling to 60 s
  (reset after 5 min up), forwards SIGTERM/SIGINT, and exits when both
  stopped. `healthcheck` connects to `helper.sock`'s status socket and to
  `events.sock` (connect, then close; servers ignore a connection closed
  without a request) and exits 1 if either refuses: a dead child is an
  unhealthy helper, never silent. Dockerfile gets `CMD ["run"]` and a
  `HEALTHCHECK`; compose sets `command: ["run"]`. No argument: usage, exit 2.
- 15b-9: **Event types** (design §4.3), matched on the message after Docker's
  timestamp, formats taken from dhcpd 4.4.3-P1 and checked with `strings(1)`
  on the pinned image's `/usr/sbin/dhcpd`:
  `dhcpack`, `dhcprelease`, `decline`, `abandoned`, `no-free-leases`,
  `ddns-update`, `ddns-failure` (the existing `ddnsFailure` pattern),
  `dhcpd-started` (the start marker), `dhcpd-config-error`, `dhcpd-died`
  (Docker `die`, with exit code), `gap`. Other lines are not events.
  `DHCPNAK` and `uid lease … is duplicate` (frequent on ns10) are not in the
  design's list and stay out (backlog if wanted).
- 15b-10: **Test lines.** `internal/dhcpevent/testdata/ns10-dhcpd.log` (corrected from `internal/helperproto/testdata/`, §7 entry 8):
  137 real lines from ns10's isc-dhcpd log (2026-12-08..10), anonymised by the
  controller (MACs `02:00:00:00:xx:xx`, names `hostNNN.example.org`, foreign
  addresses replaced; only 192.168.x kept). Types with no real line this week
  (release, decline, abandon, no free leases, failures, config error) are
  tested with lines built from the format strings.

## 2b. Rulings for 15b-2 (Claude's calls, plan 2026-12-10)

- 15b-11: **Storage.** Table `dhcp_events`, primary key = the publisher's
  event id (a duplicate is ignored: idempotent consumer); `event_cursors`
  holds `after` = the seq of the last stored event with seq > 0, written in
  the same transaction. After a spool reset the cursor follows the smaller
  seqs. Lines and names are masked again before storing.
- 15b-12: **Retention** = `MOORING_LEASE_HISTORY_DAYS` (design C4), pruned
  with the lease history, by event time.
- 15b-13: **Subscriber** (`internal/dhcpsub`) in the API: reconnect back-off
  1 s doubling to 60 s (reset after 5 min up or an event), every disconnect
  logged; `MOORING_HELPER_EVENTS_SOCKET` (compose: `/run/mooring/events.sock`);
  empty = off, logged, gate `events-unavailable`.
- 15b-14: **Live vs replay.** Events whose source time is before the
  connection's start (replay after an API outage) are stored but not
  published on SSE and do not move the gate; the gate's check at
  connection covers that period from the helper's live status.
- 15b-15: **Gate** (`internal/dhcpgate`): open iff connected, no deployment
  running, dhcpd running, drift none/clear/reformatted, and dhcpd started
  after the last applied (installed) deployment started (design §13 #5).
  Closed reasons: `deploying`, `dhcpd-died`, `dhcpd-config-error`,
  `not-running`, `drift`, `events-unavailable`, `unknown`. It re-checks only
  on `dhcpd-started`, `gap`, deployment end, a drift record or a
  (re)connection; `dhcpd-died` / `dhcpd-config-error` / deployment start
  close it directly. One helper status call per re-check, no timer.
- 15b-16: **B-123.** `GET /v1/drift` `dhcpd.state` = `stale` only when the
  file changed after the latest stored `dhcpd-started` event of the current
  dhcpd run (`loaded_at`; the log line comes after the entrypoint's chown,
  so no grace); with no such event, the state comes from the gate.
  `dhcpdStartGrace` goes. New keys `loaded_at`, `gate`.
- 15b-17: **API.** `GET /v1/dhcp-events` (filters type, ip, mac, since,
  until; newest first; limit 1..1000, default 100; opaque `next` cursor) and
  `GET /v1/dhcp-events/{id}`; SSE names `dhcp-event` and `dhcpd-gate`.
  (`/v1/events` is already the SSE stream.)
- 15b-18: **The stored work queue (design §4.6) moves to 15d**, where the
  first queued work (DNS writes) exists; 15b-2 gives the gate's state and
  `OnChange`, which the queue will listen to. A queue with no work kinds
  cannot be tested. (For Dan's plan review.)
- 15b-19: **B-124 (restart button)** needs a helper `restart` op, an API
  route and the web button; it stays in 15b-3, which therefore touches the
  helper and the API too. Other event types are record + notify only until
  watches (15e).

## 2c. Rulings for 15b-3 (Claude's calls, plan 2026-12-10; Dan: "write plan, implement it")

- 15b-20: **Restart is a pipeline operation** (`Pipeline.Restart`), exclusive
  with deployments through the same `deploying` flag and hooks, so the gate
  closes (`deploying`) and re-checks after. It reuses the helper's existing
  `restart` and `wait-ready` ops; no helper change. On "not ready" it runs
  `dhcpd -t` on the live file and returns up to 20 masked lines.
- 15b-21: `POST /v1/dhcpd/restart`: 200 loaded, 502 `dhcpd_not_ready` with
  problems, 409 `deployment_running`, 503 `helper_unavailable`, 504
  `helper_timeout`; audited; `moor.sh` needs `--go` for it.
- 15b-22: **Web:** the gate shows in the draft-bar bands (each closed reason
  except `deploying` and `drift`, which have their own signals) and on the
  drift page; restart behind a confirm; an events page (filters, paging,
  live rows); a DDNS-failure band driven by live `ddns-failure` events only,
  one band with a count, dismissable (B-051).
- 15b-23: **B-121:** the ranges panel reloads on drift events and draft
  changes, deferred while a Stage runs.

## 3. Endpoints

None in 15b-1 (the events socket is internal; documented in
`internal/helperproto` and deploy/README).

## 4. Progress

15b-1 done and deployed (PR #46, main 81d7b1e, ns10 2026-12-10). 15b-2 built 2026-12-10 on `leg/15b2-api-events` (8bb151a..4aca0cc), task reviews and the whole-branch review clean after one fix wave; awaits PR, merge and the ns10 upgrade (README §11 "Upgrade to leg 15b-2"). 15b-2 merged (PR #47, main a48602a) and deployed to ns10 2026-12-10. 15b-3 built 2026-12-10 on `leg/15b3-web-events` (3d3cefc..d8de3fb), task reviews and the whole-branch review clean after one fix wave; awaits PR, merge and the ns10 upgrade.

## 5. Results (15b-1)

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1 | `dhcpevent.Parse`: dhcpd log line to event (types §2 15b-9), `ID`, masking, cut to 512 bytes; anonymised ns10 fixture | b757915, fix cf88d91 | 3 Important fixed in round 1 |
| 2 | On-disk spool (segments, 7 d / 100 000 events, ID dedupe window) and `cursor.json` | 49d24b6 | clean |
| 3 | `Follower`: dhcpd log and Docker start/die events, resume rule, gaps; `dhcpd-died` from Inspect when the die was missed | c42409e, fix 332031d | 2 Important fixed in round 1 |
| 4 | Events socket server (`events.sock`, 0660, peer check, replay then live, heartbeats) and `Subscribe` client | 6a39120, fix ae4577f | 4 Important fixed in round 1 |
| 5 | Helper modes `serve`, `publish-events`, `run` (supervisor), `healthcheck`, `events`; Dockerfile `CMD ["run"]` + HEALTHCHECK; compose `helper-state`; README §1, §11 | 66971f8 | clean (7 Minor) |
| Final | Whole-branch review: no timer re-stream while dhcpd is stopped (no polling); `events` idle-stop summary on stderr; supervisor logs every exit with signal; first-run baseline race; README recovery steps | a2101fd | 2 Important fixed, re-review clean |

Skipped: an e2e for "publisher dies, helper turns unhealthy" (B-136);
the `TestServerBusy` race (Task 4 test) was fixed in Task 5 with a bounded
wait.

## 6. Notes for later legs

- **Contract drift 15b-2 must accept** (the plan's Global constraints are
  narrower than the code):
  - gap reason `spool-reset` (the API asked for a `seq` the spool no longer
    knows, e.g. after the volume was recreated); its `detail.end` is the
    oldest spooled event's time, or now when the spool is empty;
  - extra gap detail keys `after` and `first_seq`;
  - `dhcpd-died.detail` may carry `"from_inspect":true` (built from
    `docker inspect` because Docker's die event was missed); a late Docker
    die can then report the same death twice (over-report, never silent).
- `events` without `--follow` stops after 2 s idle and writes
  `events: stopped after 2s idle, N printed, last seq S …` to stderr, exit 0.
- A dhcpd start before the publisher's first run is not replayed: the first
  run gives a `no-cursor` gap.
- Healthcheck proves only that both sockets accept; a wedged follower stays
  healthy, and Docker does not restart an unhealthy container (B-135). 15b-2's
  API watchdog is the place to detect staleness.
- A corrupt `cursor.json` or spool segment crash-loops `publish-events`
  (logged, helper unhealthy); recovery steps are in README §11 (B-137).
- Backlog from reviews: B-132..B-138.
- The ns10 upgrade needs the new `compose.yml` (command `run`, two env
  settings, volume `helper-state`), README §11.

## 5b. Results (15b-2)

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1 | Tables `dhcp_events`, `event_cursors` (migration 0011); store methods record (idempotent, cursor in the same tx), list/page, get, latest, prune | 8bb151a | clean |
| 2 | `internal/dhcpsub`: subscribe, re-mask, store, publish live events (SSE `dhcp-event`), feed the gate; back-off 1–60 s; `dhcpevent.SubscribeNotify` | 08534c7, fix d42bd58 | 2 Important fixed (duplicate publish; gate flap on a busy refusal) |
| 3 | `internal/dhcpgate`: the dhcpd-ready gate; `Pipeline.OnDeployStart`; `driftwatch.Checker.OnRecord` | d116494, fix 1ca3506 | 1 Critical fixed (a check racing a died event reopened the gate): every gate operation serialised |
| 4 | `GET /v1/dhcp-events`, `GET /v1/dhcp-events/{id}`, the gate-based `dhcpd` block (B-123), SSE `dhcpd-gate`, retention, OpenAPI | dc01231 | clean (8 Minor) |
| 5 | Wiring in `mooring-api`, compose `MOORING_HELPER_EVENTS_SOCKET`, README §1/§11, e2e `TestAPIEventsEndToEnd` | c31dc34, fix 462bd4b | plan defect fixed: `dhcpd.state` independent of drift |
| Final | Store failures back off; gate requires dhcpd `Ready`; shutdown waits for the subscriber and rechecks; ctime error → `unknown`; README upgrade/rollback with data backup; `TestContainerRecreatedGap` made deterministic | 4aca0cc | 5 Important fixed, re-review clean |

Not built (ruling 15b-18): the stored work queue, in 15d.

## 6b. Notes for later legs (from 15b-2)

- The gate (`dhcpgate.Gate`) offers `State()` and `OnChange`; 15d's queue listens there. `OnChange` runs under the gate's operation mutex: it must not call gate operations.
- `dhcpd.state` = whether dhcpd loaded the live file (`loaded_at` = the latest stored `dhcpd-started` of the current run); drift shows in `gate.reason`. On ns10 `loaded_at` stays empty until dhcpd's next start after the upgrade.
- 15b-3 web: show the gate (`dhcpd.gate`), the events list (`/v1/dhcp-events`) and live `dhcp-event` / `dhcpd-gate`; B-124 restart needs a helper `restart` op + API route (ruling 15b-19).
- A spool reset in the helper that grows past the API's cursor before the API reconnects skips events silently (B-139): needs a spool epoch in the events protocol.
- Backlog from reviews: B-139..B-145.

## 5c. Results (15b-3)

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1 | B-125: `ns10-C3` names both ranges, the subnet and the overlap; B-116: re-arm refreshes `last` | ff96469 | controller-verified; B-116 reworked in the final wave |
| 2 | `POST /v1/dhcpd/restart`: `Pipeline.Restart` (exclusive with deployments, gate hooks), helper restart + wait-ready, `dhcpd -t` problems masked, OpenAPI, moor.sh `--go` | 004424a, fix eec52a4 | 1 Important fixed (live-file-only secrets unmasked); wait failures keep `restarted_at` |
| 3 | Web: gate bands, `RestartDhcpd` behind a confirm, `lastRestart` + `RestartResult`, drift page dhcpd section | 9045d7a, fixes ae8475d, 37ac83f | 2 Important fixed (gate band hid stale text; result vanished with the band; drift page one-shot) |
| 4 | Web: events page (filters, paging, live rows, reconnect gap notice), DDNS-failure band (B-051), sidebar | b83f140, fix 43cf6bb | 1 Important fixed (live MAC filter); paging sent `cursor` instead of `before` (fixed) |
| 5 | Web: RangesPanel reloads on drift and draft changes, deferred while staging (B-121); e2e `TestAPIRestartEndToEnd` | c8c456d, fix bc06d4d | 1 Important fixed (overlapping loads: generation counter) |
| Final | Not-ready keeps the wait reason first (no `dhcpd -t` banner on RC 0); `Rearmed` returns bool, stat before, failure retries; events read failures and malformed SSE payloads shown; OpenAPI 404; gate words | 9a63471, d8de3fb | 3 Important fixed, re-review clean |

## 6c. Notes for later legs (from 15b-3)

- `filewatch.Handler.Rearmed` now returns bool (false = retry on the next poll tick).
- The restart is a pipeline operation: it takes the `deploying` flag, so the audit and the gate see it as a deployment (reason `deploying`); a restart-specific reason is in B-147. (leg 21d: a restart has its own reason, `restarting`)
- The web holds one EventSource (`stores/drift.ts`) dispatching `drift`, `dhcpd`, `dhcpd-gate`, `dhcp-event`; new live features add listeners there.
- Backlog from reviews: B-146..B-148; B-122 half done (overlapping loads fixed).

## 7. Decision log

1. Planning, 2026-12-10, Dan: split 15b into 15b-1/2/3, sonnet builds,
   code review per part.
2. Planning, 2026-12-10, Claude: rulings 15b-1..15b-10 (§2).
3. Task 1, 2026-12-10, Claude: `dhcpevent` depends on `helperproto`
   (Mask, IsDDNSFailure, Docker); the `Subscribe` client lives in
   `dhcpevent`, no import cycle.
4. Task 3 review, 2026-12-10, Claude: when Docker's die event was missed,
   build `dhcpd-died` from Inspect (`FinishedAt`, `ExitCode`) with
   `"from_inspect":true` — real information beats a gap.
5. Task 4 fix, 2026-12-10, Claude: the per-event `seq != last+1` check
   replaces the initial overflow check on subscribe (same gap, no double
   send); adds gap reason `spool-reset`.
6. Final review, 2026-12-10, Claude: `events` without `--follow` ends on
   2 s idle with a stderr summary and exit 0 (an `--after` past the end
   rightly prints nothing); connection errors exit 1.
7. Final review, 2026-12-10, Claude: a stopped dhcpd is not re-streamed on
   a timer; the follower waits for Docker's start event (Dan's no-polling
   rule); the back-off stays for stream errors.
8. Checkpoint, 2026-12-10, Claude: ruling 15b-10's fixture path corrected
   to `internal/dhcpevent/testdata/`.
9. 15b-2 planning, 2026-12-10, Dan: plan approved ("approved, continue"),
   including the stored queue moving to 15d (ruling 15b-18).
10. 15b-2 Task 2 review, 2026-12-10, Claude: the subscriber counts as
    connected on the server's first line or after 1 s open with no line; a
    busy refusal never connects.
11. 15b-2 Task 3 review, 2026-12-10, Claude: every gate operation is
    serialised under one mutex held across its checks and `OnChange` (a
    died event waits at most one check, about 3 s).
12. 15b-2 Task 5, 2026-12-10, Claude: `dhcpd.state` keeps its meaning
    (dhcpd loaded the live file), independent of drift; corrects 15b-16's
    "loaded = gate open"; a ctime error gives `unknown` when the gate is
    closed (with the gate open it stays `loaded`, final re-review, B-145).
13. 15b-2 final review, 2026-12-10, Claude: the gate also requires dhcpd
    `Ready` (start marker seen), not only Running.
14. 15b-3 Task 3 review, 2026-12-10, Claude: the restart result lives in a
    store (`lastRestart`) shown once at the DraftBar root until dismissed;
    gate and stale bands show together with one Restart button.
15. 15b-3 Task 2 review, 2026-12-10, Claude: a wait failure after a
    successful restart is 502 `dhcpd_not_ready` with `restarted_at`; 504/503/
    409 `helper_busy` only for the restart call itself.
16. 15b-3 final review, 2026-12-10, Claude: `Rearmed` reports success; a
    failed re-arm check is retried by the safety poll (corrects B-116 as
    first built in Task 1).
