# B-163: A failed leases nudge is not retried

- **Status:** dropped (leg-25 decision 9: the safety-net read covers it)
- **Area:** API
- **Timeline group:** N9
- **Source:** leg-16b review

If the API's read-now to `mooring-leases` fails, it is not retried; one warning per failure streak, then quiet. `mooring-leases`' own read at start and the L-stale finding cover it. Consider one retry after a short back-off.
