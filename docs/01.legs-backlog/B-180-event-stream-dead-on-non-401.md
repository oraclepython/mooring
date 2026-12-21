# B-180: Event stream closed for good on a non-401 error

- **Status:** done 2026-12-21 (leg 22a, PR #129)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-19 plan review (2026-12-18)

When the browser gives up on `/api/v1/events` (a non-200 answer such as 500 or 503) and `GET /v1/session` does not answer 401, the web client leaves the stream closed until the page is reloaded (leg 19 ruling 7). Show "live updates stopped" or retry with backoff.
