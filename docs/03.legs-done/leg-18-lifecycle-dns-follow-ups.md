# Leg 18: Lifecycle and DNS follow-ups (N4)

- **Delivered:** 18a deletion safety before the first automatic deletion; 18b lifecycle and DNS minors
- **State:** merged and deployed on ns10, both parts done: 18a deletion safety ✅ done 2026-12-17 (PR #90, on ns10 at eef73d1); 18b minors ✅ done 2026-12-18 (PR #100, deployed to ns10 at fa39812, backup data.bak-4f6769c); notes [`leg-18a-deletion-safety.md`](../design/leg-18a-deletion-safety.md), [`leg-18b-lifecycle-minors.md`](../design/leg-18b-lifecycle-minors.md)
- **Backlog:** ~~[B-162](../01.legs-backlog/B-162-no-op-settings-save-is-logged.md)~~, ~~[B-159](../01.legs-backlog/B-159-15e-residuals-engine-recorder.md)~~, ~~[B-160](../01.legs-backlog/B-160-outage-table-can-grow.md)~~, ~~[B-161](../01.legs-backlog/B-161-15e-minors-store-api-web-e2e.md)~~, ~~[B-153](../01.legs-backlog/B-153-15d-minors-store-api-web-e2e.md)~~, ~~[B-157](../01.legs-backlog/B-157-53-minors.md)~~

A settings save with no changes still logs as a change (seen on ns10); outage table growth; 15d/15e residuals and minors. **Must land before the first automatic deletion, about 2026-12-27.** Medium.

## Dan's decisions (2026-12-17)

- **Split:** 18a deletion safety first, 18b minors after (18b may slip past the 27th and run alongside N1).
- **Deletion stays on** on ns10 (`delete_enabled: true`, `delete_after_days: 15`); 18a must be deployed before the first automatic deletion, about 2026-12-27.
- **First automatic deletion runs as designed** (Dan 2026-12-17, after 18a's deploy): the 17 never-seen reservations due 2026-12-27 02:58Z (below the mass-deletion guard, 17 of 40 tracked) are not untracked and `delete_after_days` stays 15.

## 18a: deletion safety (B-162, B-159 deletion path, B-160) ✅ done 2026-12-17 (PR #90, on ns10 at eef73d1)

1. B-162: a lifecycle settings PATCH that changes nothing stores nothing (as 17c2's `after == before`).
2. Start race: no engine pass before `StartWatch` records the mooring-down outage.
3. A pass cancelled at shutdown raises no `lifecycle-delete-failed`.
4. One host's failed removal does not fail the batch; the rest proceed, the failure is reported.
5. A staged deletion survives a restart and is retried.
6. An ETag race is reported as a conflict, not as a failed deletion.
7. The effect uses the engine's clock (`s.clock()`), not `time.Now()`.
8. B-160: compact or cap old outages of long-unseen tracked hosts.
9. A lost ACK (applied model unreadable) is reported, not only logged.
10. Tests first; e2e: a host past `delete_after_days` deleted through a real deployment while a second, failing host is reported.
Before deploying: a lifecycle dry run on ns10 through the API (which hosts would go on the 27th).

## 18b: minors (B-159 remainder, B-161, B-153, B-157)

B-159 remainder (`ip-mac-mismatch` repeats per renewal; host watch by IP only; hosts paired by index; daily notice limit hides a second failure); B-161; B-153; B-157.

