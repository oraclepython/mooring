# B-139: Helper spool reset past the API cursor skips events silently

- **Status:** done in leg-20 (PR #110, 2026-12-18)
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-15b2 reviews

If the helper's `helper-state` volume is recreated and the new spool grows beyond the API's stored cursor before the API reconnects, `after=N` skips the new 1..N with no gap. Fix: a spool epoch/id in the events protocol and cursor. Dan's silent-failure rule.
