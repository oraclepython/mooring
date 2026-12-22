# B-144: 15b-2 test gaps

- **Status:** done in leg-21d (PR #150, 2026-12-22); `retry_in` in leg 21c; `serve` defer order accepted
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b2 reviews

Empty last page of `/v1/dhcp-events`; 404 code; `invalid_cursor` variants; failed prune does not fail a lease sync; tests restore package vars (t.Cleanup); `serve` defer order has no seam; `retry_in` dropped from the reconnect log.
