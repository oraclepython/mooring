# B-154: Flaky `TestServerTightAppendLoop`

- **Status:** done (PR #105, issue #77, 2026-12-18)
- **Area:** Process
- **Timeline group:** N1
- **Source:** leg-15d; fixes #52/#53

`internal/dhcpevent` failed several times under gate load during leg 15d (e.g. 711 of 1000 events before the deadline) and passed on rerun. Raise the deadline or make the loop independent of machine load. Again 2026-12-11 (440 of 1000, fails on base 4e8cb98 too) while two gates ran in parallel: run gates one at a time until fixed.
