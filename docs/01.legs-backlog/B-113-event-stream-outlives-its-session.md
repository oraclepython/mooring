# B-113: Event stream outlives its session

- **Status:** open
- **Area:** Client and UI
- **Timeline group:** N8a
- **Source:** leg-14a final review M6

`GET /v1/events` keeps streaming after the session expires or the token is revoked; close streams on logout/expiry.
