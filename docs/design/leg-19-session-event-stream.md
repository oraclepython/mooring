# Leg 19: Session event stream — notes

Status: **done 2026-12-18** (merged PR #104, deployed to ns10 at c1fb6b4), planned and built on Dan's go of 2026-12-18 (plan N1, N5 and N8 with an opus
planner and an opus reviewer, implement with sonnet, open PRs, merge and deploy).
Item: N8a (B-113, from the leg-14a final review M6). Plan:
[`../plans/leg-19-session-event-stream.md`](../plans/leg-19-session-event-stream.md).
Branch `leg/19-session-event-stream` from main ffa6779. No migration, no compose or env change.

## 1. Goal

`GET /api/v1/events` (SSE) must end when the credential that opened it stops holding: on logout of
its session, on session expiry (idle or absolute), and when its token is deleted. The web client
must then go to the login (page or overlay) without a reconnect loop.

## 2. Findings (main ffa6779)

| What | Where | Today |
| --- | --- | --- |
| Stream handler | `internal/api/events.go:22` `handleEvents` | authenticates once (in `ServeHTTP`), then loops on client gone / hub event / 25 s heartbeat (`:44-69`); never looks at the credential again |
| Route | `internal/api/deployments.go:39` `GET /v1/events`; `/api/v1/...` is rewritten to `/v1/...` (`server.go:565`), `/v1` answers 410 `api_moved` (`server.go:583`) | one handler for both paths |
| Auth | `internal/api/auth.go:21` `authenticate(r, touch)`; `server.go:641-674` puts `authInfo{via, expires}` in the context | bearer → `TokenCheck`; cookie → `SessionCheck` (deletes an expired row, refuses a session whose token is gone) |
| Logout | `internal/api/session.go:248` `sessionLogout` → `store.SessionDelete` (`store/sqlite.go:525`) | ends only the authenticating session (10a-13); open streams of it go on |
| Token deletion | `store/sqlite.go:452` `TokenDelete` (token + its sessions, 10a-5); its **only** caller is the CLI `mooring-api token delete` (`cmd/mooring-api/main.go:294` `tokenDelete`, call at `:300`), a separate process on the same SQLite file | the API process gets no signal |
| Session expiry | lazy: `SessionCheck` (`sqlite.go:488`) compares `last_seen + idle` and `created_at + max` on each request; idle and max come from Mooring settings (`auth.go:33`) and may change at run time | no expiry event exists |
| Other long-lived streams | the 17d async deploy log is hub events `deploy-step`/`deploy-result` (`operations.go:82,158`) on the same stream; `extendDeadline` (`deployments.go:168`) is a blocking call with a longer write deadline, not a stream | `handleEvents` is the only stream: the fix covers all |
| Web client | `web/src/lib/stores/drift.ts:86` `connectDrift` opens one `EventSource('/api/v1/events')`; no `onerror`; opened by `web/src/routes/+layout.svelte:28-31` | browser reconnects after `retry: 3000`; once the credential is gone the reconnect gets 401, the browser gives up for good (readyState CLOSED, no loop) but the module keeps the dead `es`, so `connectDrift` never reopens: after an overlay re-login the page has no live events until reload. The overlay itself appears only on the next ordinary API 401 |
| Overlay | `web/src/lib/stores/session.ts:6` `sessionExpired`; set on any 401 (`:18`); reset only by `LoginOverlay.svelte:7` | `sessionExpired` survives a trip through `/login`, so a later return to the shell may still show the overlay |

## 3. Rulings (Claude's calls, open to Dan's correction)

1. **Logout is a signal.** A new in-memory registry `streamSet` (`internal/api/streams.go`) maps a
   session key (hex SHA-256 of the cookie value; the plaintext is never a key or logged) to the
   end channels of its open streams. `sessionLogout` deletes the row, then calls
   `s.streams.end(key)`; every stream of that session writes `session-ended` (`logout`) and
   returns at once. Why: logout is in-process, so an event is free and immediate (Dan's
   no-polling rule). Cost if wrong: none beyond ~40 lines.
2. **Register, then re-check.** The handler registers in `streamSet` before it re-authenticates
   the request once (`authenticate(r, false)`); a failure there is a plain 401. Logout deletes the
   row before it signals, so of the two orderings one side always sees the other: no stream slips
   between `ServeHTTP`'s check and its registration. Cost: one indexed query per connect.
3. **Expiry and token deletion are checked at the heartbeat.** At each existing 25 s heartbeat the
   handler re-runs `authenticate(r, false)` (no touch: a stream must not keep a session alive, as
   for `GET /v1/session`). Not ok → `session-ended` (`invalid`) and return. Why this one fallback
   to a check on a timer: token deletion happens in another process (the CLI) with no channel to
   the API, and the idle deadline moves whenever another request of the session touches it. The
   heartbeat ticker already exists, so this adds no wakeup, only one small query per stream per
   25 s (home scale: one or two streams). It also picks up a shortened idle/max setting. Cost if
   wrong: a stream ends up to 25 s after expiry or deletion — no data beyond what the token could
   already read before. Alternatives rejected: a deadline timer per stream (duplicates the check
   for < 25 s of precision and must be re-armed on every touch); an IPC from the CLI to the
   server (new socket and protocol for a rare manual act).
4. **Fail closed on a store error.** A store error at the heartbeat check logs
   `event stream: credential check failed` (`err_type` only) at Warn and ends the stream without
   an event; the browser reconnects after 3 s through the normal authentication. A store error at
   the connect re-check answers through `s.fail` (500).
5. **One terminal event.** Before ending for auth reasons the server writes exactly
   `event: session-ended` / `data: {"reason":"logout"}` or `{"reason":"invalid"}`, flushes and
   returns. Bearer streams get the same event (`invalid` only; a bearer is never logged out).
   `invalid` covers expiry and token deletion: telling them apart would take extra queries and
   the client does the same for both. OpenAPI names the event.
6. **Web: close, then route.** On `session-ended` the client closes its `EventSource` itself (no
   3 s reconnect, no 401 round trip) and tells its listeners (`onSessionEnded(reason)`). The layout
   reacts: `logout` (this tab or another) → reset notifications and go to
   `/login?next=<here>`; anything else → the login overlay (`sessionExpired`).
7. **Web: a fatal stream error asks the server.** `onerror` with `readyState === CLOSED` (the
   browser gave up: a non-200 answer) drops the dead source and reads `GET /v1/session`; only a
   401 reports `expired` to the listeners (overlay). Any other answer leaves the stream closed, as
   today (no loop either way; reopening on 5xx is out of scope: [B-180](../01.legs-backlog/B-180-event-stream-dead-on-non-401.md)). A transient error
   (`CONNECTING`) is left to the browser's own retry.
8. **Web: the stream follows the overlay.** The layout's stream effect also depends on
   `$sessionExpired`: while the overlay is up the stream is closed, after the overlay login it
   reopens (its `onopen` reloads drift, events, log, operation, bell). Entering `/login` resets
   `sessionExpired` to false (the login page replaces the overlay). This fixes the dead-stream
   finding above.
9. **E2E: one cheap step.** `TestEndToEndProxy` gains a subtest: open the stream with host b's
   cookie through the proxy, log that session out, read `event: session-ended` and
   `{"reason":"logout"}` within 5 s. It proves the final event survives the reverse proxy.
   Expiry and token deletion are covered by unit tests only (they would need a 25 s wait or a
   CLI run in the harness).

## 4. Tasks

| # | Area | Rulings |
| --- | --- | --- |
| 1 | API (`internal/api`: `streams.go`, `events.go`, `session.go`, `openapi.json`; regenerated `web/src/lib/api/schema.d.ts`) | 1–5 |
| 2 | web (`web/src/lib/stores/drift.ts`, `web/src/routes/+layout.svelte`) | 6–8 |
| 3 | e2e (`deploy/e2e/proxy_test.go`) | 9 |
| 4 | controller | review, PR, merge, deploy, tracking, checkpoint |

## 5. Deploy notes

API image only (the web is embedded); no migration, no env or compose change. Normal upgrade per
`deploy/README.md` behind Dan's go, backup first. Check after: log in to the web UI in two tabs,
log out in one; the other goes to `/login` at once.

Behaviour change: the stream no longer outlives an idle session. A tab with no API activity for
`session_idle_minutes` (default 30) now gets the login overlay about 25 s after the session
expires (the next heartbeat check), instead of looking live until its next request. Deploy check:
leave a logged-in tab idle past the idle limit; the overlay appears within ~25 s.

## 6. Open questions for Dan

- None. Note for Dan: an idle tab now shows the login overlay about 25 s after `session_idle_minutes`
  (default 30) without activity (§5); raise the setting if that is too eager.
- Ruling 3 is the one fallback to a timed check; the alternative (CLI → server IPC) is
  available if Dan wants token deletion to end streams instantly.

## 7. Results

- Commits: API 356632d (`streamSet`, logout ends streams, register-then-recheck, heartbeat
  credential check, `session-ended`, OpenAPI), web bd168c4 (`onSessionEnded`, fatal `onerror` →
  `GET /v1/session`, overlay closes/reopens the stream), e2e 9984ba0 (logout through the proxy).
- Gate `--web` green after every task. Full e2e: all green except the known #96/#97 (B-179, also on
  main); the new proxy subtest passes.
- Plan review (opus): approve with fixes, 1 important + 8 minor, all applied before building.
  Whole-branch review (sonnet): 0 critical, 0 important, 3 minor — kept as is: test waits by
  polling `count()` (test-only, copies `TestEventsEndsOnClientGone`); `'expired'` can be reported
  twice (idempotent); the layout's reaction has no unit test → checked by hand on ns10 after the
  deploy (§5), and recorded as a deferred minor.
- Deferred minors: own-tab logout navigates twice (both land on `/login`); no layout test for the
  session-ended routing.
- Dispatches: opus 3 (planner, reviewer, planner fix round), sonnet 4 (3 implementers, 1 review);
  fix rounds 0.

## 8. Notes for later legs

- B-180: the event stream stays dead after a non-401 fatal error (ruling 7).
- Own-tab logout navigates twice (both land on `/login`).
- No layout test for the session-ended routing.
- Pending for Dan: a manual two-tab logout check on ns10 (§5).


## 9. Decision log

1. §3 ruling 1, 2026-12-18, Claude's call: Logout is a signal: in-memory `streamSet` ends the session's streams at once
2. §3 ruling 2, 2026-12-18, Claude's call: Register the stream, then re-check authentication (no stream slips past logout)
3. §3 ruling 3, 2026-12-18, Claude's call: Expiry and token deletion are checked at the existing 25 s heartbeat, without touching the session
4. §3 ruling 4, 2026-12-18, Claude's call: Fail closed on a store error at the heartbeat (stream ends, browser reconnects)
5. §3 ruling 5, 2026-12-18, Claude's call: One terminal `session-ended` event with reason `logout` or `invalid`; bearer streams get `invalid`
6. §3 ruling 6, 2026-12-18, Claude's call: Web closes its own `EventSource`, then routes: logout to `/login?next=`, otherwise the login overlay
7. §3 ruling 7, 2026-12-18, Claude's call: Web: a fatal stream error asks `GET /v1/session`; only a 401 reports expiry (B-180 for 5xx)
8. §3 ruling 8, 2026-12-18, Claude's call: Web: the stream follows the login overlay (closed while up, reopened after login)
9. §3 ruling 9, 2026-12-18, Claude's call: E2E: one subtest, logout through the proxy ends the stream with `session-ended`
