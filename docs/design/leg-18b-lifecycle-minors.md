# Leg 18b: Lifecycle minors — notes

Status: **planned 2026-12-18**, waiting for Dan's go (plan, build, merge, deploy).
Item: [N4](../02.legs-index/N4-lifecycle-and-dns-follow-ups.md) (Dan's split 2026-12-17: 18a deletion
safety, 18b minors). Plan: [`../plans/leg-18b-lifecycle-minors.md`](../plans/leg-18b-lifecycle-minors.md).
Backlog: B-159 (rest), B-175, B-176, B-161, B-153, B-157. Branch `leg/18b-lifecycle-minors` from
main after 17e is merged. No migration (no schema change).

## 1. Scope

| Item | Where (anchors on the 17e branch) | Today |
| --- | --- | --- |
| B-159 mismatch | `internal/api/lifecycle_record.go:154` `lifecycleAck` | `ip-mac-mismatch` on every renewal |
| B-159 host watch | `lifecycle_record.go:219` `matchWatch` case `host` | matches by IP only |
| B-159 pairing | `lifecycle_engine.go:132-156` → `lifecycleDelete(ctx, sts, hosts)` | two slices paired by index |
| B-159 daily | `lifecycle_delete.go:384` `notifyDaily` | a second, different failure within 24 h is silent |
| B-175 | `lifecycle_delete.go:115` waiting notice | applied-after-race deletions sit in the draft unnamed |
| B-176 | `store/lifecycle.go:351` `OutageCompact`; `leases.go:558` `pruneAll` | month merge; start only |
| B-161 | watches.go PATCH, store WatchCreate/WatchUpdate, notifications.go, engine tests, web, e2e | minors |
| B-153 | dns_wiring_test.go, cmd dnsprobe_test.go, deploy/e2e/dns_test.go | test gaps |
| B-157 | `internal/dnsrec/plan_test.go:31` `TestPlan` | PTR rows run in zone `.` |

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **Mismatch once a day.** `ip-mac-mismatch` is raised at most once per (host id, lower-case MAC)
   per 24 h (`s.clock()`), in an in-memory map on `Server`; a restart may repeat it once. Entries
   older than 24 h are dropped on each check (bounded).
2. **Host watch by MAC.** A `host` watch also matches when `e.MAC` equals the host's MAC
   (case-insensitive), unless the host is a client-id host or has no MAC.
3. **Rows, not pairs.** `lifecycleDelete(ctx, rows []LifecycleRow)` and
   `stagedStillDue(st, rows)`; the engine passes its rows. No behaviour change.
4. **Keyed daily notices.** `notifyDaily` takes a `key`; the key is stored in the detail as
   `"key"`. A notice is suppressed only when the latest of its type is < 24 h old **and** has the
   same key. Keys: sorted ids joined by `,` (failed, guard, waiting); `""` for ack-lost/held.
5. **B-175: name the pending ones.** The waiting notice reads the draft head model; a due host
   missing there is "pending" (already deleted in the open draft). Detail gains `pending_ids`,
   `pending_names`; the title gains `; N already deleted in the open draft and will ship with
   its deploy`; the key includes the pending ids. No automatic reset of the human's draft.
6. **B-176.** Engine runs `pruneLifecycle` (notifications, outages, compaction) at most once per
   24 h from `pass` (field `Engine.retained`); `OutageCompact` merges consecutive closed
   outages (by start) only when the gap between them is < 24 h (overlap included), any month.
   Unwatched time added per merge < 1 day, so deletion is delayed < 1 day per merge.
7. **Minors: kept / dropped.**
   Kept (real behaviour or missing test): store WatchCreate rejects empty type/target_kind/target
   (target may be empty for `all`); WatchUpdate stores `Auto`; PATCH re-validates only a changed
   target; a retarget sets `auto` false; `unread` strict (400); engine test controls; untrack
   history reason asserted; DNSEvent error/nil-model tests; dns-probe reads the base when
   head ≠ base; TestPlan zones; glue test mutation check; web: mark-read errors shown, bell reloads
   on SSE (re)open and resets on logout, bell aria-label with count, out-of-order guard test,
   "1 day", search input out of the tablist, notifications "Load more"; e2e: lifecycle steps 3–4
   run without a lease, history checks pinned (lifecycle entry; dns kind and IP).
   Dropped:
   - lifecycleViews double query / per-GET evaluation: home scale (≈100 hosts), no user effect.
   - retrack not in one tx: failure is logged, the next ACK corrects last-seen; needs a new store method for no gain.
   - nil-store guards, `noAutoSeed` seam, shared `actionError`, empty `<th>`: taste.
   - settings form not live: one admin; reload shows the value; the PATCH ETag catches a race.
   - M6 timeout test, store paging/LastWatched gaps: not reconstructible (15e scratch gone); TestNotificationsPaging and TestLastWatched exist.
   - e2e effect struct without json tags: `encoding/json` matches case-insensitively; works.
   - e2e README "(section 3)": no longer in `deploy/e2e`; `deploy/README.md`'s "(section 3)" is right (§3 Deliver).
   - DNSOwnedSet duplicate ids: identical records; first owner wins, the next sweep recomputes.
   - large keep lists vs SQLite variable limit: home scale.
   - dnsApplied timeout: a local SQLite insert per changed zone.
   - e2e fake DNS on 0.0.0.0: must be reachable from the compose network; the key is a test value.
   - actor equality on remove: already asserted in `TestRemoveJob` (`hs[0].Actor != "tok-1"`).

## 3. Tasks

| # | Area | Rulings / items |
| --- | --- | --- |
| 1 | recorder (`internal/api/lifecycle_record.go`, `server.go`) | 1, 2 |
| 2 | deletion (`lifecycle_delete.go`, `lifecycle_engine.go`) | 3, 4, 5 |
| 3 | retention (`internal/store/lifecycle.go`, `lifecycle_engine.go`) | 6 |
| 4 | store + API minors (`store/lifecycle.go`, `watches.go`, `notifications.go`, engine tests) | 7 (store/API) |
| 5 | DNS tests (`internal/api`, `cmd/mooring-api`, `internal/dnsrec`) | 7 (B-153, B-157) |
| 6 | web (`web/src`) | 7 (web) |
| 7 | e2e (`deploy/e2e`) | 7 (e2e) |
| 8 | controller | review, PR, deploy, tracking |

## 4. Deploy notes

API code only (web is in the API image); no migration, no env change. Normal upgrade per
`deploy/README.md` (all three images on one `MOORING_VERSION`), behind Dan's go, backup first.
After: `ip-mac-mismatch` count per day falls; the first periodic retention logs
`outages compacted` / `notifications pruned` within 24 h of start.

## 5. Open questions for Dan (answered by Claude's calls above)

- None needed; ruling 5 keeps the human's draft untouched (alternative: reset only the
  lifecycle changes — more code, and a reset of a mixed draft is not possible per change).

## 6. Results

Built 2026-12-18 on Dan's go ("17d-17e, then 18b. Plan, implement, merge and deploy without asking"); planned by an opus subagent, built by sonnet subagents, verified by the controller.

- Commits: 557ae86 recorder, f4a4805 deletion, 70010d2 retention, b7203d3 DNS tests, 5287a7f watch and notification minors, ce46e9f web, 9c6c2ed e2e, aff5c84 review fixes.
- Gate green on aff5c84. Full e2e green except the two failures that also fail on main (#96, #97; B-179).
- Whole-branch review (sonnet): 0 critical, 1 important, 3 minor. Fixed: the SSE-open reload shared the full list's generation counter (the page could lose its list), and load-more had no generation guard across logout. Accepted, both err toward one extra notice, never a missing one: notices stored before 18b have no key, so the first keyed notice after the deploy repeats once; a failed draft read in the waiting notice can send one extra notice after it recovers.
- Weak spots noted: task 2's new tests first failed by not compiling rather than on an assertion; task 5 had no green gate in its own worktree (the dhcpevent disk-speed flake under load), covered by the later gates on the whole branch.
- Dispatches: opus 1 (planner, Dan asked), sonnet 10.
