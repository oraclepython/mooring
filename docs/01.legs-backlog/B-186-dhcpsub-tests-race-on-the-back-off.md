# B-186: dhcpsub tests race on the back-off variables

- **Status:** done in leg-21d (PR #150, 2026-12-22)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg 21c task 11 (2026-12-22)

`go test -race ./internal/dhcpsub -count=30` reports races between a `Run` that is still going and tests that write
`backoffMin`/`backoffMax`. Test-only, older than leg 21; the gate does not use `-race`. Fix: make the back-off a field of the
subscriber, or wait for `Run` to end before the next test sets the variables. For 21d.
