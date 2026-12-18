# B-170: TestServerTightAppendLoop depends on disk sync speed

- **Status:** done (PR #105, issue #77, 2026-12-18)
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-17b gate, 2026-12-12; GitHub issue #77

`internal/dhcpevent` `TestServerTightAppendLoop` appends 1000 fsynced events and expects
them streamed within 5 s. With a synced write at about 8 ms (laptop under IO pressure) it
fails every time, on `main` too (598/1000 events); `TestServerAppendWhileReplaying` failed
once the same way. Make the budget independent of fsync latency. Fix on its own branch
`fix/77-…` (bug rule).
