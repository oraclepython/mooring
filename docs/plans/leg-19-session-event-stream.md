# Leg 19: Session event stream — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** planned and built 2026-12-18 (tasks 1–3 done, review clean); task 4 in progress; building on Dan's go of 2026-12-18 (plan N1, N5 and N8 with an opus planner and opus reviewer, implement with sonnet, open PRs, merge and deploy).

**Goal:** end `GET /api/v1/events` on logout (signal), on session expiry and token deletion
(heartbeat check), with a terminal `session-ended` event; the web closes the stream and goes to
the login page or overlay without a reconnect loop. Notes (rulings):
`docs/design/leg-19-session-event-stream.md`.

Branch `leg/19-session-event-stream` from `main` ffa6779. Briefs:
`.superpowers/sdd/leg-19-session-event-stream/task-N-brief.md`. Gate `scripts/gate.sh --web`
after every task (task 1 changes `openapi.json`, task 2 `web/`). No migration, no compose or env
change. Order: 1, 2, 3, in place.

## Task 1 — API (`internal/api`)
- [x] `streamSet` registry; logout ends its session's streams; register-then-recheck on connect;
      credential check at each heartbeat; `session-ended` event; OpenAPI + schema regen (rulings 1–5).
      Commit `api: end event streams on logout, expiry and token deletion (leg 19)`.
## Task 2 — web (`web/src`)
- [x] `session-ended` closes the source and notifies `onSessionEnded`; fatal `onerror` asks
      `GET /v1/session`; layout routes logout → `/login`, else overlay; stream follows
      `$sessionExpired`; `/login` resets the overlay (rulings 6–8).
      Commit `web: leave the event stream and log in again when the session ends (leg 19)`.
## Task 3 — e2e (`deploy/e2e`)
- [x] `TestEndToEndProxy` subtest: logout ends the stream through the proxy (ruling 9).
      Commit `e2e: event stream ends on logout behind the proxy (leg 19)`.
## Task 4 — controller
- [ ] Read task 1's full diff (auth-sensitive): verify `s.streams.add` comes before the handler's
      `authenticate(r, false)`, both before `s.hub.Subscribe()`; `end` comes after a successful
      `SessionDelete`; whole-branch review (sonnet) with
      `review-package.diff`; fixes; gate green; `go test ./deploy/e2e -count=1` green (known
      #96/#97 aside); notes §7; PR; merge and ns10 upgrade via `mooring-deploy` on Dan's go of
      2026-12-18; tracking (B-113 done; N8a done); checkpoint.
