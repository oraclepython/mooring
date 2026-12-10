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

Plans: `docs/plans/leg-15b1-helper-events.md` (15b-2 and 15b-3 written when
their part starts).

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
- 15b-10: **Test lines.** `internal/helperproto/testdata/ns10-dhcpd.log`:
  137 real lines from ns10's isc-dhcpd log (2026-12-08..10), anonymised by the
  controller (MACs `02:00:00:00:xx:xx`, names `hostNNN.example.org`, foreign
  addresses replaced; only 192.168.x kept). Types with no real line this week
  (release, decline, abandon, no free leases, failures, config error) are
  tested with lines built from the format strings.

## 3. Endpoints

None in 15b-1 (the events socket is internal; documented in
`internal/helperproto` and deploy/README).

## 4. Progress

Ledger (scratch): `.superpowers/sdd/leg-15b1-helper-events/progress.md`.

## 7. Decision log

1. Planning, 2026-12-10, Dan: split 15b into 15b-1/2/3, sonnet builds,
   code review per part.
2. Planning, 2026-12-10, Claude: rulings 15b-1..15b-10 (§2).
