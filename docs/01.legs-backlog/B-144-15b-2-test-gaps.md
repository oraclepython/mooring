# B-144: 15b-2 test gaps

- **Status:** open (`retry_in` done in leg 21c, PR #147; the test gaps in 21d)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b2 reviews

Empty last page of `/v1/dhcp-events`; 404 code; `invalid_cursor` variants; failed prune does not fail a lease sync; tests restore package vars (t.Cleanup); `serve` defer order has no seam; `retry_in` dropped from the reconnect log.
