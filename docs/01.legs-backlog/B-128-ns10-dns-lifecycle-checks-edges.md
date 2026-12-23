# B-128: ns10 DNS-lifecycle checks: edges

- **Status:** done in leg-24 (PR #176, 2026-12-22)
- **Area:** ns10
- **Timeline group:** N7
- **Source:** leg-15a reviews

Shared-network pool check ignores a global/group `ddns-hostname` (possible false Warning); host check ignores `ddns-updates off` and gives nothing for a computed `ddns-updates`; `walk0` copies semantic's id/path rules (group-nested path untested).
