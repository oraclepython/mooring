# B-073: Warnings repeat on every write

- **Status:** done, leg 16a (2026-12-12): every kind came from the retired checks
- **Area:** API
- **Timeline group:** —
- **Source:** leg-09a §6

Mooring returns every Warning on every write (dhcpres showed only new ones). With `MOORING_PROFILE=ns10`, ns10's 25 pre-existing warnings (10 pair bases without MAC, 12 VLAN 30/40 hosts not on AdGuard only, 1 base sets DNS, 1 ads without Technitium, 1 lone ads host) appear in every response. Options: fix the data, accept, or make warnings baseline-relative core-wide. Dan to decide. 2026-12-05: 7 warnings on ns10.
