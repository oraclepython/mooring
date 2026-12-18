# B-113: Event stream outlives its session

- **Status:** done in leg-19 (PR #104, 2026-12-18)
- **Area:** Client and UI
- **Timeline group:** N8a
- **Source:** leg-14a final review M6

`GET /v1/events` keeps streaming after the session expires or the token is revoked; close streams on logout/expiry.
