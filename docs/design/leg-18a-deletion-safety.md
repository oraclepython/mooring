# Leg 18a: Deletion safety — notes

Status: **done 2026-12-17**: merged (PR #90, eef73d1) and deployed to ns10 at eef73d1 on Dan's go (backup `data.bak-526ca63`); plan approved by Dan 2026-12-17.
Item: [N4](../02.legs-index/N4-lifecycle-and-dns-follow-ups.md) (Dan's split 2026-12-17: 18a
deletion safety, 18b minors). Plan: [`../plans/leg-18a-deletion-safety.md`](../plans/leg-18a-deletion-safety.md).
Backlog: B-162, B-159 (deletion path), B-160. Branch `leg/18a-deletion-safety` from main 3aa6828.
**Deadline:** deployed to ns10 before the first automatic deletion, about 2026-12-27
(`delete_enabled: true`, `delete_after_days: 15` stay on).

## 1. Scope

The ten points of the N4 item file, 18a section. Out of scope (18b): `ip-mac-mismatch` repeats,
host watch by IP only, `sts`/`hosts` paired by index, the daily limit on failure notices
hiding a second failure; B-161, B-153, B-157.

Code today (anchors on 3aa6828):

| Point | Where | What happens now |
| --- | --- | --- |
| 1 B-162 | `internal/api/lifecycle_settings.go:231` `handleLifecycleSettingsPatch` | an equal PATCH bumps the version, writes history, notifies, publishes, kicks |
| 2 start race | `cmd/mooring-api/main.go:546` `engine.Run` starts before `:580` `StartWatch` | a first pass can run before the mooring-down outage is recorded |
| 3 shutdown | `internal/api/lifecycle_delete.go` every `lifecycleDeleteFailed` call | a cancelled ctx is reported as `lifecycle-delete-failed` |
| 4 one host | `lifecycle_delete.go:97-104` `findHostByID` inside one `Apply` | one missing/refused host fails the whole batch |
| 5 restart | `lifecycle_delete.go:128` `s.lcStaged` in memory only | after a restart the staged change looks like an open draft: `lifecycle-delete-waiting` forever |
| 6 ETag race | `lifecycle_delete.go:105`, `:139` | `draft.ErrPrecondition` from `Apply`/`Deploy` reported as a failed deletion |
| 7 clock | `lifecycle_settings.go:115` `lifecycleEffect` `time.Now()` | effect and engine can disagree; tests cannot pin it |
| 8 B-160 | `internal/api/lifecycle_record.go:238` `pruneLifecycle` | outages kept back to the oldest `since` of any tracked host: unbounded |
| 9 lost ACK | `lifecycle_record.go:103-106` `LifecycleEvent` | applied model unreadable → WARN only; the ACK's last-seen is lost and the host can age toward deletion |
| 10 tests | `internal/api/lifecycle_delete_test.go` | — |

## 2. Decisions (Claude's rulings; Dan's answers in §4)

1. **No-op PATCH (B-162).** Compare `after` with `before` ignoring `Version` and `UpdatedAt`
   (both zeroed in a copy). Equal and not a dry run: no `LifecycleSettingsPut`, no history, no
   notification, no SSE event, no kick; 200 with the stored settings, the same ETag and an
   empty effect. The `If-Match` check still runs first (a stale ETag is still 412).
2. **Start race.** Two guards. (a) `main.go`: `engine.Run` starts after `StartWatch` and
   `LifecycleSeed`. (b) `Server.watchReady atomic.Bool`, set by `LifecycleStart` whatever its
   outcome; `Engine.pass` returns `lifecycle.NextDue(nil, now)` while it is false. (b) keeps
   the order safe if `main.go` is reordered again; a failed start still sets `watchBroken`
   (unchanged), which holds staleness and deletion.
3. **Shutdown.** In the deletion path, an error with `ctx.Err() != nil` is not a failure: log
   INFO `"lifecycle delete interrupted by shutdown"`, no notification; the staged row
   (ruling 5) stays, so the next start retries.
4. **One host does not fail the batch.** Before the `Apply`, each id is checked against the
   draft model: a host already gone is dropped and logged INFO (`"lifecycle delete: already
   removed"`), not reported. If the batch `Apply` fails with anything but
   `ErrDeploymentRunning`/`ErrPrecondition`/shutdown, Mooring applies the hosts one at a time
   (one draft change each), keeps those that apply, and reports the ones that do not in one
   `lifecycle-delete-failed` with `failed: [{id, name, error}]` (masked). The applied ones are
   deployed together as usual. A failed **deployment** still fails the whole batch: dhcpd
   takes the file whole.
5. **Staged deletion survives a restart.** New store row `LifecycleStaged` (one row: `etag`,
   `ids`, `names`, `reasons` JSON, `days`, `staged_at`) with `LifecycleStagedGet/Put/Clear`.
   `lcStaged` is written through it: put when staged, clear on a finished deployment, a
   failure, `delete_enabled` off, or a changed draft head. At the first pass after a start the
   row is loaded; if the draft head still has its ETag it is deployed, else cleared and the
   normal logic decides (as today in memory).
6. **ETag race.** `draft.ErrPrecondition` from `Apply` or `Deploy` means someone changed the
   draft between our read and our write: log INFO `"lifecycle delete: draft changed, retrying"`,
   clear the staged row, kick the engine once. The next pass sees the open draft and raises
   the existing `lifecycle-delete-waiting` — that is the report; no `lifecycle-delete-failed`.
7. **Clock.** `lifecycleEffect` uses `s.clock()`. Also `lifecycleStart` (outage end) so the
   start tests can pin time. Gate and gap outages keep `time.Now()` (real event times).
8. **Outage compaction (B-160).** At the prune, closed outages that ended before the retention
   cut and that pruning must keep (because a tracked host's `since` is older) are merged into
   one outage per UTC calendar month: `[first start, last end]`, reason `compacted`. Merging
   only adds unwatched time, so hosts age more slowly — fail-safe, never an earlier deletion.
   The table is then bounded by months of age plus the outages inside retention.
   `OutageCompact(ctx, before time.Time) (int, error)` in the store, in one transaction.
9. **Lost ACK.** When the applied model is unreadable on a `DHCPACK`: `notifyDaily`
   `lifecycle-ack-lost` (error, detail `{ip, mac, time}`), and automatic deletion holds
   **until a restart** (Dan 2026-12-17): `Server.ackLost atomic.Bool`, set here, cleared only
   by `LifecycleStart`. Staleness is not held (reversible; deletion is not). During the hold
   the pass raises `lifecycle-delete-held` daily with the reason ("an ACK was lost: restart
   Mooring to resume deletion").
10. **Tests and e2e.** Test-first per point. The "real deployment" e2e is an `internal/api`
    test through the real draft pipeline and deployer with the fake helper (as
    `TestLifecycleDeleteDeploys`, `lifecycle_delete_test.go:71`), because ageing a host 15
    days needs the engine clock; the Docker e2e (`deploy/e2e`) has no clock control. One
    host past `delete_after_days` is deleted and deployed; a second, whose removal is refused
    (ruling 4), is reported in `lifecycle-delete-failed` and stays.

## 3. Endpoints

No new endpoints. `PATCH /v1/settings/lifecycle`: a PATCH that changes nothing stores nothing
(same ETag, empty effect, no history, notification or event). New notification type
`lifecycle-ack-lost`; `lifecycle-delete-failed` detail gains `failed: [{id, name, error}]`;
`lifecycle-delete-held` also carries the lost-ACK reason. New table `lifecycle_staged`
(migration 0016).

## 4. Dan's answers (2026-12-17)

- Ruling 9: hold deletion **until a restart** after a lost ACK (not 24 h).
- Ruling 4: one draft change per host in the fallback is fine.
- Before deploying: a lifecycle dry run on ns10 through the API (which hosts would go on the
  27th): `GET /v1/lifecycle` (each tracked host's age and state) projected to 2026-12-27,
  read-only; nothing is changed on ns10 for it.

## 5. Results

| Task | Built | Commits |
| --- | --- | --- |
| 1 store | `lifecycle_staged` row, `OutageCompact` | da10382 |
| 2 settings, start | no-op PATCH, `watchReady` + engine started after `LifecycleSeed`, engine clock, compaction at prune | 578a652 |
| 3 deletion path | staged row in the store, shutdown, ETag race, per-host fallback, lost-ACK hold | 6b22347, b8b001a (fix round 1) |
| 4 end to end | `TestLifecycleDeleteEndToEnd` through an engine pass | fdd7b46 |
| 5 controller | OpenAPI note 4f07d0b; final review fixes cb2a47c; results c964b5a | |

Gate green. Merged PR #90 (eef73d1), deployed to ns10 at eef73d1 2026-12-17 (images api
`cae0a51f…`, helper `d9f26de5…`, leases `e18b2b86…`; healthy, drift false, no WARN/ERROR). Sonnet: 6 dispatches, 2 fix rounds; one shortfall (task 3 tests written after
the code; every new test then shown to fail with its guard removed).

Added after the final review (Claude's rulings):
- **Staged deletion re-checked before deploying:** a staged deletion is deployed only if every
  staged host is still tracked and delete-eligible in this pass; otherwise the draft (our own
  change only) is reset and the next pass decides. A host seen again while a deployment ran is
  never deleted.
- A staged row whose draft was deployed by hand is cleared quietly (no false failure).
- A failed last-seen write on a DHCPACK is a lost ACK too (deletion holds until a restart).
- History reasons cover only the hosts actually deleted.
- The staged-row write survives shutdown (`context.WithoutCancel`); a real cancellation fails
  inside `Apply` first, so a change in the draft without a row cannot happen.

## 6. Notes for later legs

Accepted, filed in the backlog:
- M1: a draft change racing the per-host fallback leaves the applied deletions in the open draft
  (reported by `lifecycle-delete-waiting`); a later manual deploy ships them with the edit (B-175).
- M4: compaction can delay a deletion (never hasten it) by up to a month of old outages; it runs
  at start only (B-176).
- `cmd/mooring-api/mooring-api` (a local `go build`) is not gitignored; one was committed and
  removed before push (B-177).
- 18b carries the B-159 remainder (`ip-mac-mismatch` repeats, host watch by IP only, `sts`/`hosts`
  paired by index, the daily limit on failure notices hiding a second failure), B-161, B-153, B-157.
- The first automatic deletion on ns10 is due 2026-12-27 02:58Z: 17 never-seen reservations of 40
  tracked (below the mass-deletion guard). Check the `lifecycle-deleted` notification afterwards.

## 7. Decision log

1. Leg start, 2026-12-17, Dan: N4 split into 18a (deletion safety) and 18b (minors); deletion stays
   on (`delete_after_days: 15`); 18a deployed before about 2026-12-27.
2. Plan, 2026-12-17, Dan: approved; ruling 9 changed to "a lost ACK holds deletion until a restart"
   (not 24 h); ruling 4's one draft change per host is fine.
3. Rulings 1–8, 10 (§2), 2026-12-17, Claude's call, approved with the plan.
4. Final review, 2026-12-17, Claude's call: a staged deletion is deployed only if every staged host
   is still tracked and delete-eligible in the current pass, else the draft (our own change only) is
   reset — a wrong deletion is the worst outcome; cost: one pass of delay.
5. Final review, 2026-12-17, Claude's call: a staged row whose draft was deployed by hand is cleared
   quietly; a failed last-seen write on a DHCPACK is a lost ACK; history reasons only for the hosts
   deleted. M1, M4 accepted (backlog B-175, B-176).
6. Merge and deploy, 2026-12-17, Dan: "merge deploy"; PR #90 merged, deployed to ns10 at eef73d1.
7. First automatic deletion, 2026-12-17, Dan: runs as designed (the 17 never-seen reservations due
   2026-12-27 are not untracked; `delete_after_days` stays 15).
