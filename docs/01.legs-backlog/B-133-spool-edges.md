# B-133: Spool edges

- **Status:** done in leg-21c (PR #147, 2026-12-22)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b1 reviews

A failed `syncDir` at rollover leaves an empty segment and Appends fail until restart (loud, self-heals on restart); a torn tail is truncated without a log line; doc that `After` skips dropped segments and `Notify` must precede `After`.
