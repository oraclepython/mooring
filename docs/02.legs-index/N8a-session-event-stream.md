# N8a: Session event stream (security)

- **State:** Now — leg 19 (`leg/19-session-event-stream`), plan reviewed 2026-12-18; notes `docs/design/leg-19-session-event-stream.md`, plan `docs/plans/leg-19-session-event-stream.md`
- **Backlog:** [B-113](../01.legs-backlog/B-113-event-stream-outlives-its-session.md)

`GET /v1/events` keeps streaming after the session expires or the token is revoked; close streams on logout and expiry. Small; can ride with N5.
