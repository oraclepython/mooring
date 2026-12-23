# B-164: Leases nudge logs a read error at Info

- **Status:** done in leg-25 (PR #219)
- **Area:** API
- **Timeline group:** N9
- **Source:** leg-16b review

A read-now answer with `error` set (helper status, leases file or push failure) is logged at Info, not Warn. `mooring-leases` logs its own failures; raise it to Warn if it hides something.
