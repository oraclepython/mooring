# B-128: ns10 DNS-lifecycle checks: edges

- **Status:** open
- **Area:** ns10
- **Timeline group:** N7
- **Source:** leg-15a reviews

Shared-network pool check ignores a global/group `ddns-hostname` (possible false Warning); host check ignores `ddns-updates off` and gives nothing for a computed `ddns-updates`; `walk0` copies semantic's id/path rules (group-nested path untested).
