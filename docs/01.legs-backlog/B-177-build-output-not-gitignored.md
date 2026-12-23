# B-177: `cmd/mooring-api/mooring-api` is not gitignored

- **Status:** done in leg-25 (PR #220)
- **Area:** Process
- **Timeline group:** N9
- **Source:** leg-18a task 2

A local `go build` in `cmd/mooring-api` leaves a `mooring-api` binary that `git add` picks up; one was committed in leg 18a and removed before push. Add the `cmd/*/` binaries to `.gitignore`.
