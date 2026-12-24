# Leg 26: helper progress signal — notes

Status: **design approved by Dan 2026-12-23**; [plan](../plans/leg-26-helper-progress-signal.md) approved 2026-12-24. In progress.
Item: N13 (B-181). Dan, 2026-12-23: approach B, with the quiet limit of 30 minutes on by default, and this document to be written.

## 1. Goal

When Docker still answers but one of the helper's two streams (dhcpd's log, Docker's start/die events) has silently stopped delivering, or
the follower itself is blocked, Mooring notices, recovers what it missed, and says so. Today the helper stays "healthy" and events simply stop.

Not in scope: what happens when Docker or the container cannot be inspected (leg 20 covers it), dhcpd itself hanging, faster detection than
the quiet limit, an automatic restart of the helper.

## 2. Findings (main ba347fb and ns10, read-only, 2026-12-23)

| Finding | Consequence |
| --- | --- |
| Both streams run without a time limit (`follow.go`, `logsLoop` and `streamEvents`) | A hung stream looks the same as a quiet one |
| When dhcpd stops, `logsLoop` waits for a Docker start event, which only the event stream delivers | An event stream that hangs, then a dhcpd restart: the log is never followed again |
| `streamEvents` reports a missed start found by inspect as a gap, but does not wake `logsLoop` | Same result when Docker's replay no longer holds the start |
| `Health()` looks at failed inspects only | None of this shows |
| 4125 events in 13 days; the longest quiet period was 5.5 hours; 12.7 quiet periods over 30 minutes a day | Silence alone proves nothing. A 30-minute limit runs out about 27 times a day |
| ns10 has one active dynamic lease, of 7 days; reservations write no lease | Lease writes cannot serve as the second witness |
| ns10's dhcpd logs to journald; its log reaches back to 2026-11-25 | Old lines go by the host's journal volume, so the saved line can disappear without a newer dhcpd line |
| A blocked spool or follower lock also blocks the `health` op and the heartbeats | That case already turns the helper unhealthy and closes the gate |

## 3. Approaches

| Approach | Trade-off |
| --- | --- |
| A. Signals only: each stream is checked against the other when dhcpd stops or starts | No timer. A log that hangs while dhcpd keeps running is unnoticed until dhcpd next stops |
| **B. A plus a quiet limit** (Dan's choice) | Closes that blind spot and recovers the missed lines. A timer that runs out only while the log is quiet |
| C. Compare the newest log line on each status request | Faster, but a periodic Docker query (Dan declined that on 2026-12-18), and it detects without repairing |

B is the exception the no-polling rule allows: no signal exists for a log that hangs while dhcpd runs, and the check is a named fallback
that can be switched off and has a configurable period.

## 4. Design (Claude's calls, open to Dan's correction, except where marked)

1. **The streams check each other.**
   - The log stream ends: the helper inspects the container, as today. If inspect shows a stop or start that the event stream has not
     delivered within 5 s, the event stream is reopened.
   - The event stream delivers a stop, and the log stream of that run is still open 5 s later: the log stream is reopened.
   - A start found by inspect wakes the log loop, just as a delivered start does.
2. **Quiet limit (Dan: 30 minutes, on).** Counted from the last log line, or from the opening of the stream. When it runs out, both streams
   are reopened. While dhcpd is stopped there is no log stream; the limit then reopens the event stream only, so a missed start is found.
3. **Reopening** is the existing reconnect: the old stream is closed first, then the log is read from one second before the saved position,
   lines up to the saved one are skipped, and the spool drops repeated events by id. The existing gaps stay as they are: `log-rotated` when
   the first line back is newer than the saved one, `container-recreated` when the id changed. The event stream resumes from its saved time
   and is compared with inspect, as today.
4. **Silent after reopening.** The saved line normally comes back at once, which proves the new stream works. If nothing comes within 30 s,
   the helper reads the same period once without following, with a 30 s bound:
   - it ends empty: there is nothing to deliver. Healthy; the stream stays open;
   - it returns lines, fails or does not end: the log stream is stuck only if the stream still delivers nothing 2 s after that read.
     `Health()` says so, and the reopening is repeated with the existing
     back-off (1 s to 30 s) until a line arrives or the bounded read ends empty.
5. **Blocked follower.** Each loop notes when it starts to handle a line or event and clears the note when done. `Health()` reports stuck when
   one has taken 2 minutes or more. Computed when asked, no timer, like the inspect failures.
6. **A hang is reported only on proof:** the reopened stream (or inspect, for the event stream) brings something more than 2 s older than the
   moment the old stream was closed, which it never delivered. Then:
   - a Warn in the helper's log;
   - a new event type `stream-hung` (source `publisher`; detail: which stream, the last time it delivered, when the hang was found), shown
     with the other events;
   - a notification of severity warning, at most one a day.
   It is not a gap: the missed events follow it with their own times. If some are really gone, the gap from point 3 is stored as well.
   An ordinary quiet period leaves no event and no notification.
7. **Stuck uses what exists.** The healthcheck fails, the API disconnects with the problem in `subscriber.last_error`, and the gate closes as
   `events-unavailable`. It clears by itself. Docker does not restart an unhealthy container, and Mooring does not either.
8. **Settings**, on the helper, named like the drift safety poll: `MOORING_HELPER_QUIET_CHECK` (`on` by default, `off`) and
   `MOORING_HELPER_QUIET_CHECK_S` (1800 by default, 300 to 86400). `off` leaves approach A. Points 4 to 7 hold either way.

What Dan will notice: normally nothing. After a hang, the missed events appear at most about 30 minutes late (once the log has been quiet that
long), with one `stream-hung` entry and one notification. If it cannot be repaired, `docker compose ps` shows the helper as unhealthy and the
gate is closed.

## 5. Limits accepted

- A hang on a running dhcpd is noticed 30 minutes after the last delivered line, not sooner.
- The event stream alone hanging on a busy network is noticed when dhcpd stops. It carries nothing else, so nothing is late before that.
- With the quiet check off, three hangs stay unnoticed: a log that hangs while dhcpd runs, both streams hanging together, and the event
  stream hanging while dhcpd is stopped, which hides the next start.

## 6. Tests

- Fake Docker, short limits: each point of section 4, including a normal quiet period (no event), an emptied log (healthy), a rotated log (gap),
  a silent reopened stream (stuck, then clear), a hung event stream across a restart, a missed start found by inspect, a blocked handler.
- Real Docker and the pinned dhcpd: a small socket proxy between the helper and Docker that freezes one stream while other requests pass.
- API and web: the new event type is stored, filtered and shown; one notification a day.

## 7. Shipping

Helper, API and web change, so all three images are built as usual. `compose.yml` passes the two optional settings; no migration is expected.
dhcpd is not restarted.
