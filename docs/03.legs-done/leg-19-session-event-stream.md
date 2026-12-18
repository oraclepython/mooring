# Leg 19: Session event stream (N8a)

- **Delivered:** the GUI event stream (`GET /api/v1/events`) ends when its session is logged out, expires, or its token is deleted; it sends one `session-ended` event and the web client routes to login
- **State:** merged and deployed on ns10: ✅ done 2026-12-18 (PR #104, merged c1fb6b4, deployed to ns10 at c1fb6b4); notes [`leg-19-session-event-stream.md`](../design/leg-19-session-event-stream.md) · plan [`leg-19-session-event-stream.md`](../plans/leg-19-session-event-stream.md)
- **Backlog:** ~~[B-113](../01.legs-backlog/B-113-event-stream-outlives-its-session.md)~~; follow-up [B-180](../01.legs-backlog/B-180-event-stream-dead-on-non-401.md)

Logout ends the session's streams at once (in-process signal); expiry and token deletion are checked at the existing 25 s heartbeat. No migration. Pending for Dan: a manual two-tab logout check on ns10.
