# B-148: 15b-3 test gaps

- **Status:** open (RangesPanel with the real `onDrift` and `reloadEvents` after a filter change done in leg 22c, PR #139; the Go and e2e gaps in leg 21)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b3 reviews

No `internal/draft` unit test for `Pipeline.Restart` error branches; no test that the gate follows a restart through the real wiring; e2e restart has no `t.Cleanup` restoring the file; RangesPanel tests mock `onDrift`; no test for a `reloadEvents` answer after a filter change.
