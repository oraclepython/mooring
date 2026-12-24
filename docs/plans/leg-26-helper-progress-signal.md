# Leg 26: helper progress signal — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved by Dan 2026-12-24, including the merge and the ns10 deployment; in progress.

**Goal:** a stream that silently stops, or a blocked follower, is noticed, repaired from the saved position, and reported.

**Architecture:** each loop of `dhcpevent.Follower` keeps owning its stream and can now close and reopen it, on the quiet limit or when the
other loop shows it missed something. What is new goes into `internal/dhcpevent/quiet.go`; `follow.go` calls it. The API only learns one event type.

**Spec:** [`leg-26-helper-progress-signal.md`](../design/leg-26-helper-progress-signal.md) (design approved by Dan 2026-12-23); "point N" below is its section 4.

Briefs and ledger: `.superpowers/sdd/leg-26-helper-progress-signal/`, written after approval. One branch `leg/26-helper-progress-signal`, one PR.
Every task: the test first and seen red, gate, full diff read by the controller (this is the event pipeline).

## Global constraints

- Fixed times, package variables so tests can shorten them: `witnessWait` 5 s, `silentAfter` 30 s, `confirmTimeout` 30 s, `hungProof` 2 s;
  the existing `stuckAfter` (2 min) also bounds a blocked handler.
- Quiet limit: `Follower.QuietAfter time.Duration`, 0 = off. The helper's default is 1800 s.
- A stream that we close and reopen skips the back-off. The back-off stays for errors, ends and a stuck log.
- `stream-hung` only after a reopening that we forced, and at most once per reopening. A quiet period, a plain disconnect and a helper restart never produce it.
- No new ticker and no periodic inspect. Every timer is one-shot and belongs to an open stream or to the wait of a stopped dhcpd.
- The event JSON gets no new field (subscribers refuse unknown ones); the text goes into `line`, the data into `detail`.

## Review focus

Cases the design implies and that are easy to miss; each has a test in the task named.

- A line that arrives just as the quiet limit runs out is stored once, not lost or doubled (task 1).
- A long backlog after a hang gives one `stream-hung` event, before the missed events (task 1).
- The helper is stopped during the 30 s waits or the bounded read: it ends at once and saves its position (tasks 1 and 2).
- Docker replays an old stop when the event stream opens: the healthy log stream is not reopened (task 2).
- dhcpd is restarted normally, many times: no `stream-hung`, no extra gap (tasks 2 and 6).

## Tasks

- [ ] **Task 1: quiet limit and stuck log** (points 2, 3, 4, 6; new `internal/dhcpevent/quiet.go`, `follow.go` `logsLoop` and `Health`, `event.go`)
  - Interfaces: `DockerAPI` gains `LogLines(ctx, container, since, fn) error` (`helperproto.Docker` has it). New `StreamHung = "stream-hung"` and
    `StreamHungEvent(now time.Time, stream string, last time.Time) Event`: source `publisher`, detail `{"stream":"log"|"docker","last":<time or null>,"found":<time>}`,
    line `the <dhcpd log|Docker event> stream had stopped delivering; last delivery <time>; reopened`.
  - Each opening of the log gets its own context. No line at all within `silentAfter`: one `LogLines` over the same period, bounded by
    `confirmTimeout`, while the stream stays open. Empty: healthy. A line, an error or a timeout: stuck, close, back off, reopen.
  - `Health()` problem: `the log stream of <target> delivers nothing since <RFC 3339>, though Docker has lines`, or `…, and reading the log failed: <error>`.
    Cleared by the next line or an empty bounded read.
  - Proof of a hang: after a forced reopening, a line newer than the saved one and more than `hungProof` older than the reopening.
  - Tests: hung stream, limit runs out: missed lines stored in order after one `stream-hung`; ordinary quiet: reopened, no event, no gap; limit 0: never
    reopened; line at the limit stored once; saved line rotated out: `stream-hung` and the `log-rotated` gap; silent and empty: healthy, still open; silent
    with lines, with an error, with a timeout: stuck, then clear when a line comes; the first run with an empty log is healthy; stop during each wait.
- [ ] **Task 2: the streams check each other** (points 1, 2, 3, 6; `follow.go` `logsLoop`, `eventsLoop`, `streamEvents`; `quiet.go`)
  - The log ends and inspect shows a start or stop newer than the cursor's `EventTime`: the events loop is told, and reopens its stream if that is still so
    after `witnessWait`.
  - A stop is delivered, dated after the open log stream was opened, and that same stream is still open after `witnessWait`: the log is reopened.
  - The quiet limit reopens the event stream too; while the log loop waits for a start, the limit reopens the event stream only.
  - When an event stream opens and inspect shows dhcpd running while the log loop waits for a start, the log loop is woken.
  - Proof of a hang for the event stream: after a forced reopening, a replayed event newer than the saved time and more than `hungProof` older than
    the reopening, or a start or stop that only inspect shows.
  - Tests: event stream hung across a stop and start: `dhcpd-died` stored, log followed again, one `stream-hung`; the same with an empty replay (from inspect); start
    missed while stopped: found at the limit; stop delivered, log hung: reopened, missed lines stored; replayed old stop: log not reopened; ten normal
    restarts: no `stream-hung`, no gap; container recreated while the event stream hangs: one `container-recreated` gap; stop during each wait.
- [ ] **Task 3: blocked follower** (point 5; `follow.go`, `quiet.go`)
  - Each loop stamps the start of handling a line or event and clears it after. `Health()` problem: `the follower is blocked on a <log line|Docker event> since <RFC 3339>`.
    Order in `Health()`: inspect failure, stuck log, blocked follower.
  - Tests: a handler blocked past `stuckAfter` is reported, shorter is not, cleared when it goes on; an idle stream is never reported; a held spool lock makes
    `Probe` fail within its own limit (pins finding 7 of the design).
- [ ] **Task 4: settings** (point 8; `cmd/mooring-helper/main.go`, `modes.go`, `deploy/compose.yml`, `.env.example`, `README.md` §1, §4, §11, `deploy/e2e/compose_test.go`)
  - `MOORING_HELPER_QUIET_CHECK` `on`|`off`, `MOORING_HELPER_QUIET_CHECK_S` 300 to 86400; blank = default (`on`, 1800). Errors:
    `MOORING_HELPER_QUIET_CHECK=%q: want on or off`, `MOORING_HELPER_QUIET_CHECK_S=%q: want 300 to 86400 seconds`. The seconds are checked also when it is off.
  - README: what an unhealthy helper with these problems means and what to do (restart the helper; its position is saved), and "Upgrade to leg 26".
  - Tests: defaults, off, bounds 299, 300, 86400, 86401, not a number; the follower gets the value; compose starts with both unset and passes both.
- [ ] **Task 5: API and web** (point 6; `internal/api/dhcpevents.go`, `cmd/mooring-api/main.go` `OnEvent`, `openapi.json`, `schema.d.ts`, `web/src/lib/stores/events.ts`)
  - `stream-hung` in the type filter, the `DhcpEventType` enum and the web's filter list; the page shows its `line`.
  - `(*Server).StreamHungEvent(dhcpevent.Event)`: `notifyDaily` with type `dhcp-stream-hung`, severity `warning`, title
    `the helper had stopped receiving the <dhcpd log|Docker events>; it reopened the stream`, one fixed key.
  - Tests: stored, listed and filtered; two events in a day, one per stream: one notification; the next after 24 hours: a second; the gate and the lifecycle
    do not move on it; the web lists it.
- [ ] **Task 6: real Docker** (design section 6; `internal/dhcpevent/follow_docker_test.go`, new `freezeproxy_test.go`)
  - A Unix socket proxy before Docker's socket that can freeze one open connection, chosen by request path (`/logs` or `/events`), while new ones pass.
  - Tests, with the pinned dhcpd and short limits: log frozen, dhcpd restarted: died and started stored, one `stream-hung`; event stream frozen, dhcpd
    restarted: the same, and the log is followed; nothing frozen, three restarts: no `stream-hung`, no gap beyond `no-cursor`.
  - Run once against a `journald` container as well, by hand if the laptop's Docker allows it, because ns10 uses that driver; the result goes into the notes.

## Close-out

- [ ] One sonnet review over the whole branch, one fix round, full e2e, PR.
- [ ] Deploy to ns10 (new `compose.yml`, no migration, dhcpd not restarted). Before and after: helper healthy, drift false, gate open, newest event advancing.
- [ ] After the first day on ns10: no `stream-hung` without cause, and the helper stayed healthy across the quiet periods.
- [ ] Tracking and checkpoint; B-181 done, N13 to `legs-done`.

## Order and risks

- Tasks 1, 2, 3 in this order (same files), then 4, 5, 6.
- **A false "unhealthy" closes the gate** and with it DNS work. That is the costliest mistake here, so stuck needs two independent answers: a silent stream and a
  bounded read that found lines or failed.
- **Reopening could double or lose lines.** It uses the reconnect that already runs in production, and task 1 pins both.
- Rollback: `MOORING_HELPER_QUIET_CHECK=off` removes the timer only; otherwise the old images and the old `compose.yml`. No stored format changes; an older
  API stores the unknown event type and only its filter does not offer it.
