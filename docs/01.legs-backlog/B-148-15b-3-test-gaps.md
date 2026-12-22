# B-148: 15b-3 test gaps

- **Status:** done in leg-21d (PR #150, 2026-12-22); web parts in leg 22c
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b3 reviews

No `internal/draft` unit test for `Pipeline.Restart` error branches; no test that the gate follows a restart through the real wiring; e2e restart has no `t.Cleanup` restoring the file; RangesPanel tests mock `onDrift`; no test for a `reloadEvents` answer after a filter change.
