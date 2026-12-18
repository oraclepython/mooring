# N8a: Session event stream (security)

- **State:** Next (not approved; Dan chooses)
- **Backlog:** [B-113](../01.legs-backlog/B-113-event-stream-outlives-its-session.md)

`GET /v1/events` keeps streaming after the session expires or the token is revoked; close streams on logout and expiry. Small; can ride with N5.
