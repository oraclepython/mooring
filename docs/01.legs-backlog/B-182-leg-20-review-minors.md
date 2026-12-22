# B-182: Leg 20 review minors

- **Status:** done in leg-21c (PR #147, 2026-12-22)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-20 whole-branch review and plan (2026-12-18)

1. A crash between moving a damaged spool to `spool.corrupt` and appending the `spool-corrupt` gap leaves no helper-side gap; the epoch change still gives a `spool-reset`, except on the first connect after the leg-20 upgrade (very narrow window).
2. The `health` op is answered `busy` at `maxEventConns`, so the healthcheck reports unhealthy then; let `health` bypass the cap.
3. Corruption found while streaming (not at open) is only a logged error, repeated on every reconnect.
4. Start-up race: the API's gate-open leases nudge can run before the leases socket exists (WARN "leases nudge failed" on each upgrade; see also B-163).
