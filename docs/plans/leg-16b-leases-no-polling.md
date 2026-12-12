# Leg 16b: No status polling in mooring-leases — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Goal:** `mooring-leases` stops asking dhcpd's status every 10 s; the API
triggers its reads on gate opening and `dhcpd-started`. Notes:
`docs/design/leg-16b-leases-no-polling.md`.

## Task 1 — leasewatch without the status poll (`internal/leasewatch`)

- [x] Tests first (`loop_test.go`):
  - Delete `TestStartTriggersSync` and `TestStartLoopHoldsPushes`.
  - Drop `StatusPoll`/`LoopWindow` from the harness (line ~114 and ~288).
  - New `TestNoStatusCallsWhenIdle`: after the start push, 300 ms with no
    event → no helper status call.
  - New `TestReadNowPushesOwedRead`: start with dhcpd not ready → no push;
    set ready; read-now → stored, and the snapshot carries the read.
- [x] `loop.go`:
  - Remove `StatusPoll`, `LoopWindow`, the ticker, `poll()`, and the
    fields `lastStart`, `lastChange`, `inLoop`, `pendingStart`.
  - Replace the first `l.poll(ctx)` with `l.sync(ctx)`.
  - Drop `!l.inLoop` from `healthy` and from the safety net's heartbeat
    condition.
  - Update the comments.
- [x] Gate green. Commit `leasewatch: no status poll; reads on events, read-now and the safety net (leg 16b)`.

## Task 2 — the API nudges mooring-leases (`internal/api`, `cmd/mooring-api`)

- [x] Tests first (`internal/api/leasesnudge_test.go`, fake socket that
  counts requests):
  - `GateChanged(open)` → one read-now.
  - `GateChanged(closed)` → none.
  - `LeasesEvent(dhcpd-started)` → one.
  - `LeasesEvent(dhcpack)` → none.
  - Socket missing → one warning, no panic.
  - 5 nudges while the first one blocks → at most 2 requests.
- [x] `internal/api/leasesnudge.go`:
  - `(*Server).nudgeLeases(cause string)` runs in the background, one at
    a time with one pending; it calls `s.readNow` with `LeasesWait`.
  - Warn once per failure streak, `leases nudge failed`, with the cause
    and the error. Info `leases nudge` with the cause and stored/preview.
  - `(*Server).LeasesEvent(e)`: if `e.Type == dhcpevent.Started`, nudge.
- [x] `GateChanged` (`dhcpevents.go:52`): `if st.Open { s.nudgeLeases("gate-open") }`.
- [x] `cmd/mooring-api/main.go:740`: `OnEvent` also calls `handler.LeasesEvent(e)`.
- [x] Gate green. Commit `api: trigger mooring-leases reads on gate opening and dhcpd starts (leg 16b)`.

## Controller

- [x] Gate green. Read the full diff (pipeline code). Run a sonnet re-review on the branch.
- [x] `docs/backlog.md`: B-111 done. PR; ask Dan "merge PR #N?".
- [x] Deploy behind Dan's go (`mooring-deploy`). Check the logs as in the notes §4. `legs-index.md`: N3 ✅.
