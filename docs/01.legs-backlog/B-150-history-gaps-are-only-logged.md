# B-150: History gaps are only logged

- **Status:** done in leg-21
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15c final review F2/F3

A failed backfill is logged at ERROR and retries stop once a live entry exists; a crash between a row becoming applied and the hook leaves a gap. Nothing in the API or page says history is incomplete. Add a flag or a catch-up.
