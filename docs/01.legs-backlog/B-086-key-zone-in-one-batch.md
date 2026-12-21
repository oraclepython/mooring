# B-086: Key + zone in one batch

- **Status:** done 2026-12-21 (leg 22d, PR #141)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-10c §6

Bodies holding a key secret are never queued (localStorage, D7), so a new key and a zone using it need two steps. Option: hold secret-bearing ops in memory only.
