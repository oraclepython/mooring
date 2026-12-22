# B-145: 15b-2 residuals

- **Status:** done in leg-21c (PR #147, 2026-12-22); the ctime case accepted
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b2 final re-review

While the store keeps failing, each subscriber retry opens the gate briefly (at 1, 2, 4 … 60 s); dhcpd running but not Ready shows reason `not-running`; a ctime read error with `loaded_at` set and the gate open shows `loaded`, not `unknown` (ruled acceptable).
