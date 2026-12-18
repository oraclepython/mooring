# N8a: Session event stream (security)

- **State:** ✅ done 2026-12-18 (PR #104; merged c1fb6b4, deployed to ns10 2026-12-18) — leg 19, notes `docs/design/leg-19-session-event-stream.md`
- **Backlog:** ~~[B-113]~~(../01.legs-backlog/B-113-event-stream-outlives-its-session.md)

`GET /v1/events` keeps streaming after the session expires or the token is revoked; close streams on logout and expiry. Small; can ride with N5.
