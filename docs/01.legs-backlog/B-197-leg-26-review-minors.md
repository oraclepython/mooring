# B-197: Leg 26 review minors

- **Status:** parked
- **Area:** Deploy and ops
- **Timeline group:** Parked minors
- **Source:** leg 26, tasks 3 and 5, 2026-12-24

- `closeIdle` in `internal/dhcpevent/quiet.go` refuses to close a stream that has just delivered (`len(g.beat) > 0`); no test covers that race.
- The call of `StreamHungEvent` in `cmd/mooring-api/main.go` (`OnEvent`) has no test; the function itself does.
