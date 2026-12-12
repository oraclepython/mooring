# Leg 16b: No status polling in mooring-leases — notes

Status: done. Plan approved by Dan 2026-12-12 ("yes, proceed"). Merged as PR #65 (main 09f9e43), deployed to ns10 2026-12-12 17:20Z (backup data.bak-d5ea554, compose.yml/.env.d5ea554). After the deploy: the API logged `leases nudge` (cause gate-open, stored) and mooring-leases `leases pushed` (62); validate ok, 0 findings; drift false, gate open. Review minors deferred to the backlog at the checkpoint: a failed nudge is not retried (one warning per streak); read-now `error` logged at Info; replayed old `dhcpd-started` events cause one extra read.
Backlog: B-111. Candidate N3 in `docs/legs-index.md`. Dan's rule: events and
signals first, a poll only as a configurable safety net.
Plan: `docs/plans/leg-16b-leases-no-polling.md`. Branch
`leg/16b-leases-no-polling` from main d5ea554.

## 1. What polls today

`internal/leasewatch` (run by `mooring-leases`) has three timers:

| Timer | Period | Purpose | In 16b |
| --- | --- | --- | --- |
| `StatusPoll` | 10 s, fixed | asks the helper's status socket, to see dhcpd starts, start loops and catch up a read made while dhcpd was not ready | **removed** |
| `SafetyNet` | 300 s, `MOORING_LEASES_SAFETY_NET_S` 30–3600 | catches a missed inotify event; pushes an unchanged file as the heartbeat the API's L-stale finding rests on | **kept** (Dan 2026-12-12) |
| `PushRetry` | 30 s | retry after a failed push | kept (a back-off, not a poll) |

## 2. Design (Dan 2026-12-12: "API triggers it")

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
  ready → push; otherwise a preview, remembered as owed (`unpushed`) and
  pushed by the next read-now or safety net;
- drops its own start-loop detection (`LoopWindow`): the gate is the
  authority on dhcpd's health, and a read while dhcpd is ready is correct
  even during a flapping period.

No change to the helper, compose, environment or the OpenAPI document.

## 3. Rulings

- Nudge on every `dhcpd-started`, even when the gate is closed: `sync`
  checks readiness itself, and the event arrives before the gate sees it
  (`dhcpsub` calls `OnEvent` before `Gate.Event`). Cost if wrong: one
  extra file read per dhcpd start.
- No new setting for the nudge: it uses `LeasesWait` (default 10 s) as its
  timeout, like `POST /v1/leases/sync`.

## 4. Delivery

One code PR (Dan says "merge"), then a deploy of the `mooring-api` and
`mooring-leases` images behind Dan's go (`mooring-deploy`). After the
deploy: the API logs `leases nudge` on start (the gate opens), and
`mooring-leases` logs `leases pushed` right after it; no status calls in
between.
