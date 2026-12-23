# B-130: Case-only rename leaves `ddns-hostname` in the old case

- **Status:** done in leg-24 (PR #173, 2026-12-22)
- **Area:** API
- **Timeline group:** N7
- **Source:** leg-15a final review

Rename follows only an exactly equal value, so `Host1` → `host1` keeps `Host1` as the DNS name.
