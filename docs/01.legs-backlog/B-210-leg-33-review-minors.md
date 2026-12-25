# B-210: Leg 33 minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 33, its review, 2026-12-25

Known, from reading the code; none was seen to happen.

1. DBOS gives a workflow that used up its recovery attempts an end time, so the clean-up (`Runner.Prune`) deletes it after 30 days and the problem `recovery_used_up` disappears with it. Older than leg 33. Fix: prune only by the statuses that really ended.
2. `Runner.Open` does not end with the request, and DBOS retries a locked database without limit; a stop would wait for a check that hangs so.
3. The same leftovers that come back after a clean start are not notified again; nor is a change beyond the first 20 when the total stays the same.
4. A leftover first workflow of an operation hides that its second one (`<id>.2`) is gone; the first still shows as open.
