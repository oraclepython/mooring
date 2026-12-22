# B-106: Shared socket listen helper

- **Status:** done in leg-23b (PR #161, 2026-12-22)
- **Area:** Client and UI
- **Timeline group:** N6
- **Source:** leg-9b §6

`listen()` (umask, 0660, group) is duplicated in `cmd/mooring-helper` and `cmd/mooring-leases`.
