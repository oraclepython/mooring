# Leg 15e: Watches and lifecycle — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`). Steps use checkbox (`- [ ]`) syntax.

**Goal:** Mooring knows when each reservation's device was last seen. It
removes the DNS records of devices gone for 14 days, optionally deletes
reservations gone for 90 days by an automatic deployment, lets Dan manage
watches and lifecycle settings through the API and web UI, and keeps a
stored notification list.

**Architecture:**
- **Store:** migration 0014 holds watches, per-host lifecycle rows,
  outages (time not watched), the lifecycle settings row and
  notifications.
- **`internal/lifecycle`:** pure; computes watched time, states,
  projections and the effect of a settings change.
- **Recorder (API side):** turns dhcpd events and gate changes into last
  seen, outages and notifications.
- **Engine:** evaluates every host on events, settings changes, deployments
  and one due-time timer.
  - Stale hosts are excluded from the DNS runner's desired set (15d does
    the removal).
  - Delete-eligible hosts are removed by an automatic deployment.
- **Web:** a Lifecycle page, a block on the reservation page, and
  notifications in the header.

**Tech stack:** Go (ent + Atlas migration 0014), Svelte 5 + TypeScript,
vitest; types flow from OpenAPI to `schema.d.ts`.

**Spec:** `docs/design/2026-12-08-dns-lifecycle-design.md` §4.3–§4.5,
§5–§5.4, §6.2, §7, §13, §14. Rulings 15e-1..15 are in
`docs/design/leg-15e-watches-lifecycle.md` §2. They are binding and are not
repeated here.

**Parts:**
- 15e-1 = Tasks 1–3 (data and recording; nothing is acted on).
- 15e-2 = Tasks 4–7.
- 15e-3 = Tasks 8–10.

All on `leg/15e-watches-lifecycle`.

## Global constraints

- **Dan's rules:**
  - No silent failures: every refused or failed lifecycle action is a
    notification plus a log line at WARN/ERROR.
  - No polling: timers are only the engine's due-time timer (1 h floor,
    24 h ceiling) and the existing DNS safety-net sweep.
  - Synthetic ids in URIs.
  - Never print secrets or tokens.
- **Anti-goals (design §3), tested:**
  - Nothing is deleted because Mooring was not watching (outages do not
    count).
  - No automatic action goes without a history entry.
  - Removing a watch never deletes anything.
- **Automatic deletion starts off** (`delete_enabled` default `false`, §14
  #1). Nothing in this leg turns it on.
- **Ids:** `watch=<uuid v7>`, `notification=<uuid v7>`.
- **Endpoints (Problem shape for errors; all need auth):**
  - `GET /v1/watches?type=&target_kind=&target=` → `{items: [Watch]}`.
  - `POST /v1/watches` `{type, target_kind, target, notify?}` → 201 +
    `Location`.
    - 422 codes: `server_event`, `invalid_type`, `invalid_target_kind`,
      `unknown_target` (host/subnet id not in the applied model),
      `invalid_target` (bad IP or MAC, or a non-empty target with `all`).
    - 409 `duplicate_watch`.
  - `GET /v1/watches/{id}`.
  - `PATCH /v1/watches/{id}`: the same fields and codes.
  - `DELETE /v1/watches/{id}` → 204.
  - Unknown id → 404 `not_found`.
  - Watch JSON: `{id, type, target_kind, target, notify, auto, created}`.
  - `GET /v1/settings/lifecycle` → the object + `ETag: "<version>"`.
  - `PATCH /v1/settings/lifecycle`:
    - needs `If-Match`: missing → 428 `precondition_required`, stale → 412
      `precondition_failed` (the codes `etag.go` uses);
    - partial body;
    - → 200 `{settings, effect}` + new ETag;
    - `?dry_run=1` → 200 `{settings, effect}`, with nothing stored and no
      ETag change.
  - Settings JSON: the seven fields of design §5.1 with their names. Effect
    JSON: `{stale: [Item], delete: [Item]}`, where Item is `{id, name, ips,
    last_seen, state}`.
  - `GET /v1/lifecycle?state=&q=&sort=last_seen|delete_at|name` →
    `{items: [LifecycleRow], counts: {active, stale, not_tracked,
    never_seen}}`.
    - LifecycleRow: `{id, name, ips, mac, tracked, last_seen, last_mac,
      state, stale_at, delete_at, watch_id}`.
    - `stale_at` is the projection, or the stored marked time when stale.
    - `delete_at` is null unless `delete_enabled`.
    - `watch_id` is the tracking watch's id, or null.
  - `GET /v1/reservations/{id}` gains read-only `lifecycle`: the
    LifecycleRow without `id`, `name`, `ips` and `mac`.
  - `GET /v1/notifications?unread=1&type=&limit=&next=` → `{items, next,
    unread}`. `limit` is 1..1000, default 100; paging as
    `/v1/dhcp-events`.
  - `POST /v1/notifications/{id}/read` → 204.
  - `POST /v1/notifications/read` (all) → 200 `{marked}`.
- **SSE (existing hub):**
  - `notification` (the row);
  - `lifecycle` (`{ids: [...]}` of hosts whose row changed);
  - `lifecycle-settings` (the settings).
- **History:** cause `lifecycle` is accepted by `GET /v1/history?cause=`.
  Entry shapes as in rulings 15e-8, 15e-10 and 15e-14.
- **Web:**
  - Sidebar: "Lifecycle" after "DNS".
  - Header: a notification bell with the unread count, linking to
    `/notifications`.
  - Stale hint copy (ruling 15e-15) verbatim.

## Review focus

1. **Mooring down for a week, then back:** no host goes stale for that
   week.
   - The start outage covers the downtime.
   - The gate-closed outage covers the time the helper was unreachable.
   - Tests in Tasks 2 and 3.
2. **Untrack a stale host:** its DNS records come back (desired again)
   and it is never deleted. Re-track: the clock restarts from the re-track
   time, not the old last seen. Tests in Tasks 5 and 6.
3. **Delete eligibility while Dan has an open draft:**
   - nothing is staged;
   - one `lifecycle-delete-waiting` notification per day;
   - once Dan deploys or resets, the deletion runs and is attributed to
     `mooring`.
   - Tests in Task 7.
4. **A `dhcpack` on a reserved IP from another MAC (no client id):** last
   seen does not move, and an `ip-mac-mismatch` notification appears. With
   a client id the ACK counts. Tests in Task 3.
5. **Lowering `stale_after_days` from 14 to 3:**
   - the PATCH answer's `effect.stale` lists exactly the hosts aged 3–14
     watched days;
   - they go stale at once, and their DNS sweep is queued;
   - one settings history entry and one notification are added.
   - Tests in Tasks 4 and 6.

---

## Part 15e-1 — data and recording

### Task 1: Store — watches, host lifecycle, outages, settings, notifications

**Files:**
- `internal/store/ent/schema/{watch,hostlifecycle,outage,lifecyclesetting,notification}.go`.
- Migration `0014_lifecycle.sql`: `go run ./gen -dir migrations -name
  lifecycle` in `internal/store`.
- `internal/store/lifecycle.go`, `lifecycle_test.go`.
- The `Store` interface in `store.go`, and `migrate_test.go`.

**Pattern to copy:** `internal/store/dns.go` + `schema/dnsfinding.go` +
`dns_test.go`.

**Interfaces (produces):**

```go
var ErrDuplicate = errors.New("store: duplicate")

type Watch struct{ ID, Type, TargetKind, Target string; Notify, Auto bool; Created time.Time }
type WatchQuery struct{ Type, TargetKind, Target string } // "" = any
WatchCreate(ctx, w Watch) (Watch, error)            // assigns ID and Created; ErrDuplicate on type+target_kind+target
WatchGet(ctx, id string) (Watch, error)             // ErrNotFound
WatchList(ctx, q WatchQuery) ([]Watch, error)       // Created asc, ID asc
WatchUpdate(ctx, w Watch) (Watch, error)            // Type, TargetKind, Target, Notify; ErrNotFound, ErrDuplicate
WatchDelete(ctx, id string) error                   // ErrNotFound
WatchDeleteTarget(ctx, kind, target string) ([]Watch, error) // returns the deleted

type HostLifecycle struct{ HostID string; TrackedSince time.Time; LastSeen *time.Time; LastMAC string; StaleMarked *time.Time }
HostLifecycleEnsure(ctx, hostID string, since time.Time) (HostLifecycle, error) // insert if absent; existing returned unchanged
HostLifecycleRetrack(ctx, hostID string, since time.Time) error // TrackedSince = since, LastSeen = nil, StaleMarked = nil
HostSeen(ctx, hostID string, at time.Time, mac string) (moved bool, err error) // creates the row (TrackedSince = at) if absent; LastSeen/LastMAC only move forward
HostMarkStale(ctx, hostID string, at *time.Time) error // nil clears
HostLifecycles(ctx) ([]HostLifecycle, error)
HostLifecycleDelete(ctx, hostID string) error

type Outage struct{ ID string; Start time.Time; End *time.Time; Reason string }
OutageOpen(ctx, start time.Time, reason string) error // no-op while an open outage exists
OutageClose(ctx, end time.Time) error                 // closes the open one (End = max(end, Start)); no-op if none
OutageAdd(ctx, start, end time.Time, reason string) error // closed interval; end <= start → no row
Outages(ctx, since time.Time) ([]Outage, error)       // every outage with End nil or End > since, Start asc
LastWatched(ctx) (time.Time, bool, error)             // max(newest dhcp_events.received_at, newest outage End)
OutagePrune(ctx, before time.Time) (int, error)       // closed, End < before

type LifecycleSettings struct {
    TrackingNewReservations, StaleEnabled bool; StaleAfterDays int
    DeleteEnabled bool; DeleteAfterDays int
    DynamicCleanupEnabled bool; DynamicGraceMinutes int
    Seeded bool; Version int64; UpdatedAt time.Time
}
func DefaultLifecycleSettings() LifecycleSettings // true, true, 14, false, 90, true, 60; Seeded false; Version 0
LifecycleSettingsGet(ctx) (LifecycleSettings, error) // defaults when no row
LifecycleSettingsPut(ctx, s LifecycleSettings, ifVersion int64) (LifecycleSettings, error) // ErrStale when stored Version != ifVersion; stores Version = ifVersion+1, UpdatedAt = now

type Notification struct{ ID, Type, Severity, Title, Entity string; Detail json.RawMessage; Time time.Time; ReadAt *time.Time }
type NotificationQuery struct{ Unread bool; Type string; Limit int; After string } // After = opaque cursor
NotificationAdd(ctx, n Notification) (Notification, error) // assigns ID; Time = now when zero
Notifications(ctx, q NotificationQuery) (items []Notification, next string, unread int, err error) // Time desc, ID desc
NotificationRead(ctx, id string, at time.Time) error // ErrNotFound; already read: unchanged
NotificationReadAll(ctx, at time.Time) (int, error)
NotificationLatest(ctx, typ string) (Notification, bool, error)
NotificationPrune(ctx, before time.Time) (int, error)
```

**Tests first (`lifecycle_test.go`):**
- `TestWatchCRUD`: create two watches; a third with the same
  type+kind+target → `ErrDuplicate`; update one onto the other's key →
  `ErrDuplicate`; list is filtered and ordered; deleting an unknown id →
  `ErrNotFound`.
- `TestWatchDeleteTarget`: returns exactly the deleted watches.
- `TestHostSeenForwardOnly`: seen at t2, then at t1 < t2 → LastSeen stays
  t2 and `moved == false`.
- `TestHostSeenCreatesRow`: an unknown host gets `TrackedSince = at`.
- `TestHostLifecycleEnsureKeeps`: an existing row is not reset;
  `Retrack` clears LastSeen and StaleMarked.
- `TestOutageOpenClose`:
  - an open outage, then a second `OutageOpen` → still one row;
  - `OutageClose` sets End;
  - `OutageAdd` with end ≤ start → no row;
  - `Outages(since)` excludes outages ending before `since` and includes
    the open one.
- `TestLastWatched`: max of an event's `received_at` and an outage end;
  empty store → `false`.
- `TestLifecycleSettingsDefaultsAndVersion`: Get on an empty store
  returns the defaults with Version 0; Put(0) → Version 1; Put(0) again →
  `ErrStale`.
- `TestNotificationsPaging`: 5 rows, limit 2 → pages of 2/2/1, `next` ""
  at the end, and `unread` counts all unread; `ReadAll` marks them all;
  `Prune` removes the old ones.
- The migration test includes 0014.

Gate: `scripts/gate.sh`. Commit `store: watches, host lifecycle, outages,
lifecycle settings, notifications (leg 15e)`.

### Task 2: `internal/lifecycle` (pure) and `semantic.Reservations`

**Files:**
- `internal/lifecycle/lifecycle.go`, `lifecycle_test.go`.
- `internal/conf/semantic/reservations.go`, `reservations_test.go`.

**Interfaces (produces):**

```go
package lifecycle
const (Active = "active"; Stale = "stale"; NotTracked = "not_tracked"; NeverSeen = "never_seen")
type Interval struct{ Start time.Time; End *time.Time } // End nil = still open
type Settings struct{ StaleEnabled bool; StaleAfter time.Duration; DeleteEnabled bool; DeleteAfter time.Duration }
func FromStore(s store.LifecycleSettings) Settings // days × 24 h
type Host struct{ ID, Name, MAC string; IPs []string; Tracked bool; TrackedSince time.Time; LastSeen *time.Time; LastMAC string }
type Status struct{ HostID, State string; Age time.Duration; StaleAt, DeleteAt *time.Time; DeleteEligible bool }
func Watched(from, now time.Time, outs []Interval) time.Duration // (now-from) minus the union of outages clipped to [from, now]; ≥ 0
func Evaluate(h Host, s Settings, outs []Interval, now time.Time) Status
func Effect(hs []Host, before, after Settings, outs []Interval, now time.Time) (stale, del []string) // ids newly stale / newly delete-eligible under after, sorted
func NextDue(sts []Status, now time.Time) time.Duration // earliest future StaleAt/DeleteAt − now, clamped to [1h, 24h]; 24h when none
func Reason(h Host, deleteAfterDays int) string
```

**Rules pinned:**
- `since = max(LastSeen, TrackedSince)`, and `Age = Watched(since, now,
  outs)`.
- `StaleAt` is `now + (StaleAfter − Age)` when tracked, `StaleEnabled`
  and not yet stale; otherwise nil.
- `DeleteAt` is the same with `DeleteAfter` when `DeleteEnabled`.
- An open outage in progress means the projections are nil (the clock
  stands still).
- `Reason` gives `stale: not seen for 90 days (last DHCPACK
  2026-09-09 14:02 from 02:aa:bb:cc:dd:ee)`, with UTC and minute
  precision, or `stale: never seen since tracking began 2026-12-12`.

`semantic.Reservations(m *model.Model) []Reservation`, with
`Reservation{ID, Name, MAC string; ClientID bool; Addresses []string}`:
- built from `facts(m)` (`unique.go:65`);
- ID = `model.Host.ID`;
- MAC canonical lower-case with colons, "" if none;
- Addresses: dotted quads only, in declaration order.

**Tests first:**
- `TestWatchedSubtractsOutages`: overlapping and nested outages are
  counted once; an outage partly before `from` is clipped; an open outage
  runs to `now`.
- `TestEvaluateStates` (table):
  - not tracked → `not_tracked` with nil projections, whatever the age;
  - never seen, age 3 d → `never_seen`, `StaleAt = now + 11 d`;
  - never seen, age 15 d → `stale`;
  - seen 2 d ago → `active`;
  - seen 20 d ago with a 10 d outage → `active` (age 10 d);
  - `StaleEnabled = false` → never `stale`;
  - `DeleteEnabled`, age 91 d → `DeleteEligible`.
- `TestEffectLowersThreshold`: hosts aged 2, 5, 13 and 20 d; before 14,
  after 3 → `stale == [5 d, 13 d hosts]` (the 20 d one was already stale).
- `TestNextDueClamp`: none → 24 h; due in 10 min → 1 h; due in 3 h →
  3 h; due in 3 days → 24 h.
- `TestReasonText`: both forms, verbatim.
- `TestReservations`: MAC host, client-id host, two fixed addresses, a
  host-name fixed address (excluded), a host in a group.

Gate. Commit `lifecycle: watched-time clock and host states (leg 15e)`.

### Task 3: Recorder — last seen, outages, notifications

**Files:**
- `internal/api/notify.go`, `internal/api/lifecycle_record.go`, and tests.
- `cmd/mooring-api/main.go` (wiring).

**Interfaces:**
- **Consumes** Tasks 1–2; `dhcpgate.State`; `subnetFunc` (`leases.go`);
  `appliedModel` (`dns_wiring.go`).
- **Produces:**

```go
func (s *Server) Notify(ctx context.Context, typ, severity, title, entity string, detail any) // stores + SSE "notification"; on store error logs ERROR (never fails the caller)
func (s *Server) LifecycleEvent(e dhcpevent.Event)       // subscriber OnEvent; main chains it with DNSEvent (LifecycleEvent first)
func (s *Server) LifecycleGate(st dhcpgate.State)        // called from GateChanged: closed → OutageOpen(now, reason), open → OutageClose(now)
func (s *Server) LifecycleStart(ctx context.Context) error // start outage [LastWatched, now] reason "mooring-down"; OutageOpen(now, "starting") if the gate is not open
func (s *Server) SetLifecycleKick(f func())             // Task 6's engine wake-up
func (s *Server) kick()                                 // calls it; no-op while unset (Tasks 4, 5 use this)
func matchWatch(w store.Watch, e dhcpevent.Event, hosts []semantic.Reservation, subnetCIDR func(id string) string) bool
```

**Behaviour (rulings 15e-2, 15e-3, 15e-4, 15e-13):**
- **`dhcpack`:**
  - Find the reservation whose `Addresses` contain `e.IP` in the applied
    model.
  - If the MAC matches, or the host has a client id: call `HostSeen`.
    When `moved`, publish SSE `lifecycle {ids}` and kick the engine.
  - Otherwise: a `warning` notification `ip-mac-mismatch`, title
    `<ip> answered to <mac>, reserved for <name>`.
- **Every host event:** each watch with `notify: true` that matches adds
  one `info` notification `watch-match`, title `<type> <ip|mac> (<watch
  target>)`, entity = watch id.
- **Server events:** `dhcpd-died` and `dhcpd-config-error` add an `error`
  notification. `gap` adds a `warning` notification, plus
  `OutageAdd(start, end, "gap")`; a null start becomes the `received_at`
  of the previous stored event (a store query, newest before this one).
- **Wiring in `main.go`:**
  - subscriber `OnEvent: func(e) { handler.LifecycleEvent(e);
    handler.DNSEvent(e) }`;
  - `GateChanged` calls `LifecycleGate`;
  - `LifecycleStart` runs before the subscriber starts;
  - the daily prune task also calls `NotificationPrune` and `OutagePrune`
    with the lease-history cutoff.

**Tests first:**
- `TestLastSeenMACMatch`: the ACK's MAC equals the host's → last seen
  set.
- `TestLastSeenClientID`: another MAC, the host has a client id → counts.
- `TestLastSeenMismatch`: another MAC, no client id → no move, plus one
  `ip-mac-mismatch` notification naming the IP, MAC and host.
- `TestWatchMatchNotifies`: covers host, ip, mac, subnet (by IP, and
  `no-free-leases` by `detail.network`) and all; a `notify: false` watch
  adds nothing.
- `TestGateOutages`: closed → open makes one closed outage with the
  reason.
- `TestStartOutage`: `LastWatched` 3 days ago → a 3-day outage
  `mooring-down`.
- `TestGapOutageNullStart`: the start comes from the previous event.
- `TestNotifyStoreErrorLogs`: a failing store → ERROR log, no panic.

Gate. Commit `api: record last seen, outages and notifications (leg 15e)`.

## Part 15e-2 — behaviour

### Task 4: Lifecycle settings API; the runner reads grace and clean-up

**Files:**
- `internal/api/lifecycle_settings.go` and its test.
- `internal/dnsrec/plan.go`, `runner.go` and tests.
- `internal/api/dns_wiring.go`, `internal/api/dns.go` (remove accepts
  `dynamic_leftover`).
- `internal/api/history.go` (cause `lifecycle`).
- OpenAPI.

**Interfaces:**
- **Produces:**
  - `RegisterLifecycleSettings()` routes.
  - `func (s *Server) lifecycleHosts(ctx) (hosts []lifecycle.Host, outs
    []lifecycle.Interval, set store.LifecycleSettings, err error)`: the
    applied model's reservations joined with the lifecycle rows and the
    `dhcpack` host watches (Tracked), plus the outages and the settings.
    Shared with Tasks 6 and 8.
  - `func (s *Server) lifecycleEffect(ctx, before, after
    store.LifecycleSettings) (Effect, error)`, using `lifecycle.Effect`
    over `lifecycleHosts`.
  - `dnsrec.PlanInput.DynamicCleanup bool`.
  - `dnsrec.ReasonDynLeftoverKept = "dynamic_leftover"`.
  - `Runner.Settings func(ctx) (store.LifecycleSettings, error)`: nil
    means the defaults.
  - The constant `Grace` is removed. Its uses are `time.Duration(s.DynamicGraceMinutes) * time.Minute`.
- **Consumes:** Task 1 settings, Task 2 `Effect`, Task 3 `Notify`, and
  `s.kick` (Task 6; nil-safe).

**Behaviour:**
- GET and PATCH as in the Global constraints and ruling 15e-10.
- The validation messages name the field, e.g. `delete_after_days must be
  greater than stale_after_days (14)`.
- After a successful PATCH: one history entry, a
  `lifecycle-settings-changed` notification with `detail = effect`, SSE
  `lifecycle-settings`, and an engine kick.
- The planner, with `DynamicCleanup == false`: where it would emit
  `KindRemove`/`ReasonDynLeftover`, it emits `KindReport`/`dynamic_leftover`.
- `POST /v1/dns/findings/{id}/remove` accepts `dynamic_leftover`.
- `dnsLeasesEnded` uses the stored grace.

**Tests first:**
- `TestSettingsGetDefaults`: ETag `"0"`.
- `TestSettingsPatchValidation` (table), each with the field in the
  problem's errors:
  - stale 0 and 366;
  - delete ≤ stale;
  - delete 3651;
  - grace 4 and 1441;
  - `delete_enabled` with `stale_enabled = false`;
  - an unknown field → 400.
- `TestSettingsPatchIfMatch`: missing → 428, stale → 412.
- `TestSettingsDryRunStoresNothing`: the version is unchanged and
  `effect` is filled.
- `TestSettingsPatchEffectAndHistory`: the Review focus #5 data. `effect.stale`
  ids are exact; one history entry has cause `lifecycle` and the whole
  object before and after; one notification.
- `TestPlanDynamicCleanupOff`: the past-grace `dyn-` record → a report
  `dynamic_leftover`, not a removal.
- `TestRunnerGraceFromSettings`: grace 5 min, ended 6 min ago → removed.
- `TestRemoveAcceptsDynamicLeftover`.
- `TestHistoryCauseLifecycle`.

Gate. Commit `api: lifecycle settings; DNS grace and clean-up from settings (leg 15e)`.

### Task 5: Watches API, automatic tracking, seeding

**Files:**
- `internal/api/watches.go` and its test.
- `internal/api/lifecycle_track.go` and its test.
- `internal/api/server.go:343` (register the `OnApplied` hook after
  `recordHistory`).
- OpenAPI.

**Interfaces:**
- **Produces:**
  - `RegisterWatches()`.
  - `func (s *Server) lifecycleApplied(ctx, a draft.Applied) error`: the
    `OnApplied` hook.
  - `func (s *Server) LifecycleSeed(ctx) error`: called once at start,
    after `LifecycleStart`.
  - `func (s *Server) watchHistory(ctx, w store.Watch, action, by, actor string) error`.
- **Consumes:** Task 1, `semantic.Reservations`, `draft.ActorOf`, `s.kick`.

**Behaviour:**
- **Validation and codes:** as in the Global constraints and ruling
  15e-1. Host and subnet ids are checked against the applied model (not
  the draft). MACs are normalised.
- **Re-track:** creating a `dhcpack` host watch for a host that was not
  tracked calls `HostLifecycleRetrack(host, now)`. This is Review focus
  #2: the clock restarts.
- **Effects of a change:**
  - every create, delete or retarget of a `dhcpack` host watch kicks the
    engine;
  - every watch create or delete writes a history entry (ruling 15e-14);
  - PATCH writes no history entry unless the target changed, and then the
    entry has action `changed`.
- **`lifecycleApplied`:** ruling 15e-9. Hosts that are new in After get
  `HostLifecycleEnsure(now)`, plus an automatic watch when
  `tracking_new_reservations`. Hosts gone from After get
  `WatchDeleteTarget("host", id)` and `HostLifecycleDelete`. It never
  fails the deployment: errors are returned to the hook runner, which logs
  them.
- **`LifecycleSeed`:** when not `seeded`: every reservation gets
  `HostLifecycleEnsure(now)` and an automatic watch (`ErrDuplicate`
  ignored). Then `seeded = true`, via `LifecycleSettingsPut` with the
  current version. Watch history entries for seeding have `by: automatic`
  and actor `mooring`.

**Tests first:**
- `TestWatchCreateCodes` (table): `server_event` for `gap`;
  `invalid_type`; `invalid_target_kind`; `unknown_target` for an unknown
  host id; `invalid_target` for a bad IP or MAC, or `all` with a target;
  `duplicate_watch` 409.
- `TestWatchCRUDRoundTrip`: create, get, patch notify, delete → 404.
- `TestDeleteTrackingWatchUntracks`: the host's state becomes
  `not_tracked`; the reservation still exists in the applied model.
- `TestRetrackRestartsClock`: old last seen 30 d; delete then re-create
  the watch → `TrackedSince` is now and `LastSeen` is nil.
- `TestAppliedNewHostTracked`: and with `tracking_new_reservations =
  false`, it has a row but no watch.
- `TestAppliedDeletedHostCleaned`.
- `TestSeedOnceOnly`: seed; delete one watch; seed again → it is not
  re-created.
- `TestWatchHistoryEntries`.

Gate. Commit `api: watches CRUD, automatic tracking and seeding (leg 15e)`.

### Task 6: Engine — states, stale transitions, DNS exclusion

**Files:**
- `internal/api/lifecycle_engine.go` and its test.
- `internal/dnsrec/runner.go` (the `Exclude` field) and its test.
- `cmd/mooring-api/main.go`.

**Interfaces:**
- **Produces:**

```go
type Engine struct{ /* unexported */ }
func (s *Server) NewLifecycleEngine() *Engine
func (e *Engine) Run(ctx context.Context) // loop: evaluate, then wait for kick or timer (lifecycle.NextDue)
func (e *Engine) Kick()                   // non-blocking, coalescing (buffered chan of 1)
func (s *Server) lifecycleRows(ctx) ([]LifecycleRow, error) // lifecycleHosts (Task 4) + lifecycle.Evaluate; shared with Task 8
func (s *Server) StaleHosts(ctx) (map[string]bool, error)   // ids marked stale (StaleMarked != nil); the runner's Exclude
// dnsrec:
Runner.Exclude func(ctx context.Context) (map[string]bool, error) // nil = none; applied to DNSDesired's result in sweepJob and hostJob
```

**Behaviour (rulings 15e-5, 15e-6, 15e-7):**
- **One pass:**
  - Compute the statuses.
  - For each host whose state is `stale` and `StaleMarked == nil`: call
    `HostMarkStale(now)`, add a `warning` notification `host-stale` (title
    `<name> not seen for <D> days: DNS records removed`), and enqueue the
    DNS sweep of its zones.
  - For each host with `StaleMarked != nil` that is now `active` or
    `not_tracked`: clear the mark, add an `info` notification
    `host-active-again` (only when `active`), and enqueue the sweep.
  - Publish SSE `lifecycle` with the changed ids.
  - Then run Task 7's deletion step.
- **Zones to sweep:** `dnsrec.ZonesChanged(desired with host,
  desired without host)` on the applied model.
- **Not watching:** while the gate is closed, the pass computes nothing
  and only re-arms the timer.
- **Wiring:**
  - `Runner.Exclude = handler.StaleHosts`;
  - `handler.SetLifecycleKick(engine.Kick)`;
  - `bg.run(engine.Run)`;
  - kicks also on gate open and in `lifecycleApplied`.

**Tests first:**
- `TestEngineMarksStaleOnce`: two passes → one notification and one
  sweep job.
- `TestEngineActiveAgain`: an ACK after stale → the mark is cleared, a
  sweep is queued, and an `host-active-again` notification is added.
- `TestEngineUntrackStaleRestoresDNS`: the mark is cleared, the sweep is
  queued, and the host is not in `StaleHosts` (Review focus #2).
- `TestEngineGateClosedDoesNothing`.
- `TestEngineOutageDelaysStale`: last seen 20 d ago with a 10 d outage →
  not stale (Review focus #1).
- `TestEngineLoweredThresholdActsAtOnce`: PATCH 14 → 3 then a kick → the
  hosts aged 3–14 d are marked (Review focus #5).
- `TestRunnerExcludeRemovesOwned` (dnsrec): an excluded host's owned A
  and PTR → removed (`leftover_removed`); with writes off →
  `would_remove`.

Gate. Commit `api: lifecycle engine, stale hosts leave DNS (leg 15e)`.

### Task 7: Automatic deletion deployment

**Files:**
- `internal/draft/history.go` (`WithAutomatic`, `CauseLifecycle`) and its
  test.
- `internal/draft/deploy.go` (`pr.cause` from the context).
- `internal/api/history_record.go` (`By`/`Reason` from `Applied`).
- `internal/api/lifecycle_delete.go` and its test.

**Interfaces:**
- **Produces:**

```go
// draft:
const CauseLifecycle = "lifecycle"
func WithAutomatic(ctx context.Context, cause string, reasons map[string]string) context.Context // reasons: host id → reason
// Applied gains: Automatic bool; Reasons map[string]string
// recordHistory: By = "automatic" when a.Automatic; e.Reason = a.Reasons[e.Entity] when set
// api:
func (s *Server) lifecycleDelete(ctx context.Context, sts []lifecycle.Status, hosts []lifecycle.Host) // called at the end of each engine pass
```

**Behaviour (ruling 15e-8):**
- **Nothing to do** when `!delete_enabled` or there are no eligible hosts.
- **Mass-deletion guard first:** eligible > tracked/2 and > 3 → a
  `lifecycle-delete-held` notification, at most once per day (use
  `NotificationLatest`); return.
- **Draft not empty** (head ≠ base): a `lifecycle-delete-waiting`
  notification at most once per day; return.
- **Otherwise:**
  - Use the context `draft.WithActor(ctx, "mooring", "lifecycle")` +
    `WithAutomatic(ctx, CauseLifecycle, reasons)`.
  - Call `pipeline.Apply(ctx, headETag, desc, edit)`, where `edit`
    removes each eligible host (`findHostByID(...).remove()`) and `desc`
    has `Method "DELETE"`, `Path "/v1/reservations"`, and Summary
    `lifecycle: delete N reservation(s) not seen for D days`.
  - Then call `pipeline.Deploy(ctx, newETag, deployer)`.
- **Success:** an `info` notification `lifecycle-deleted` listing the
  names.
- **Apply refused, or Deploy failed:** an `error` notification
  `lifecycle-delete-failed` with the masked error, and a WARN log. A
  staged change stays in the draft. No retry while the draft is not
  empty.
- **`ErrDeploymentRunning`:** retry on the next pass, with no
  notification.

**Tests first** (fake deployer as in `deployments_test.go`):
- `TestLifecycleDeleteDeploys`: two eligible hosts → one deployment;
  history entries `deleted`, `by: automatic`, `actor: mooring`, cause
  `lifecycle`, reason verbatim; the hosts are gone from the applied
  model; one `lifecycle-deleted` notification.
- `TestLifecycleDeleteWaitsForDraft`: an open draft → nothing staged; one
  waiting notification across two passes on the same day, and a second
  one after 24 h (fake clock); after a reset the deletion runs (Review
  focus #3).
- `TestLifecycleDeleteGuard`: 4 of 6 tracked eligible → held, nothing
  staged.
- `TestLifecycleDeleteDisabledByDefault`: default settings with an
  eligible age → nothing.
- `TestLifecycleDeleteDeployFails`: the deployer fails → the change
  stays in the draft and a failed notification is added.
- `TestManualDeployStillManual` (draft): without `WithAutomatic`, the
  cause is `deploy` and `By` is `manual`.

Gate. Commit `api: automatic deletion of long-gone reservations (leg 15e)`.

## Part 15e-3 — reads, web, e2e

### Task 8: Read API — lifecycle list, reservation field, notifications

**Files:**
- `internal/api/lifecycle.go`, `internal/api/notifications.go`, and
  tests.
- `internal/api/reservations.go` (`hostView`, line 171: add `lifecycle`).
- OpenAPI + `web/src/lib/api/schema.d.ts` (regenerated).

**Behaviour:** as in the Global constraints, from `lifecycleRows`
(Task 6).
- `state` filter: one of the four states, else 400 `invalid_state`.
- `q` matches name, IP or MAC (case-insensitive).
- `sort` defaults to `name`; `delete_at` sorts nulls last.

**Tests first:**
- `TestLifecycleListFilterSort`;
- `TestLifecycleCounts`;
- `TestReservationHasLifecycle`, including a not-tracked host
  (`watch_id: null`);
- `TestNotificationsAPI` (paging, `unread`, read one, read all, unknown id
  → 404);
- `TestOpenAPICoversLifecycle` (the existing OpenAPI route test picks up
  the new routes).

Gate. Commit `api: lifecycle list, reservation lifecycle, notifications (leg 15e)`.

### Task 9: Web — Lifecycle page, reservation block, notifications

**Files:**
- `web/src/routes/lifecycle/+page.svelte` and `lifecycle.test.ts`.
- `web/src/lib/components/LifecycleBlock.svelte` (used in
  `routes/reservations/[id]`) and its test.
- `web/src/lib/stores/notifications.ts` and its test.
- `web/src/lib/components/Header.svelte` (bell).
- `web/src/routes/notifications/+page.svelte` and its test.
- `Sidebar.svelte` (Lifecycle after DNS).

**Behaviour (design §5.2, mock-up there):**
- **Settings form:**
  - Every change runs the dry run (debounced 300 ms) and shows `Preview:
    N become stale now, M eligible for deletion` with the names on hover.
  - Save sends the PATCH with If-Match.
  - A 412 shows "Settings changed elsewhere — reload".
  - Field errors use `FieldError`.
- **Table:** Name (link to the reservation), IP, Last seen, State,
  "Deleted in" (days from `delete_at`, "—" when null), and Track/Untrack.
  - Track is POST `/v1/watches` with `{type: "dhcpack", target_kind:
    "host", target: id, notify: false}`; Untrack is DELETE of
    `watch_id`, behind Confirm.
  - State filter tabs; search box.
  - Live: a refetch on SSE `lifecycle` and `lifecycle-settings`, with a
    stale-response guard (B-122's lesson).
  - Stale rows show the hint (ruling 15e-15) verbatim.
- **`LifecycleBlock`:** the same fields and the Track/Untrack button, on
  the reservation page.
- **Notifications:**
  - The store loads `?unread=1` at start and prepends on SSE
    `notification`.
  - The header bell shows the unread count (hidden at 0).
  - `/notifications` lists them all with severity colour, mark read, and
    "Mark all read".

**Tests first (vitest):**
- the preview text after a field change (mocked dry run);
- Save sends If-Match;
- a 412 message;
- Untrack opens Confirm, then sends DELETE;
- the stale hint is present only on stale rows;
- the bell count updates on a mocked SSE `notification`;
- "Mark all read" zeroes the count;
- the sidebar order.

Gate (includes the web tests and build). Commit `web: lifecycle page,
reservation lifecycle, notifications (leg 15e)`.

### Task 10: e2e, README, close-out

**Files:**
- `e2e/` lifecycle test (pattern: `TestDNSEndToEnd`).
- `deploy/README.md` §11 "Upgrade to leg 15e" (migration 0014 → take the
  data backup; first start seeds tracking for every reservation;
  `delete_enabled` stays off).
- `docs/design/leg-15e-watches-lifecycle.md` §4–§5.

**e2e (`deploy/e2e/lifecycle_test.go`, on `startDNSE2E`):** the compose
stack cannot age data by days, and no fake-clock env variable is added to
production code. So the e2e proves the real event path, and the stale and
delete paths are proven by Tasks 6–7, which run against a real SQLite
store, the fake DNS server and a fake clock.
1. After start, `GET /v1/lifecycle` shows the e2e reservation `dns01`
   with `tracked: true`, `never_seen` and a `watch_id` (seeding).
2. A DHCP client container with `dns01`'s MAC (pattern
   `ddns_test.go:69`) gets its ACK → `waitFor` `last_seen` set, `active`,
   `last_mac` equal.
3. DELETE the tracking watch → `not_tracked`; `GET /v1/history?cause=lifecycle`
   has the watch's `deleted` entry. POST it again → tracked,
   `last_seen: null`.
4. PATCH settings `stale_after_days` 14 → 7 → `effect` empty, ETag
   bumped; `GET /v1/notifications?unread=1` holds
   `lifecycle-settings-changed`.

Gate + `go test ./e2e/...`. Commit `e2e: lifecycle stale and delete; README upgrade to 15e (leg 15e)`.

## Self-review notes

- §4.4 watches CRUD → T1, T5; auto `dhcpack` → T5.
- §4.5 routing: `dhcpack` → last seen (T3); `gap` → clocks (T3).
- §5 last seen, stale, delete, safety rules → T2, T3, T6, T7.
- §5.1 settings and the effect → T4. §5.2 web → T9. §5.3 hint → T9.
- §5.4 grace setting → T4.
- §6.2 stale/delete as DNS triggers → T6 (sweep); delete goes through the
  applied deployment's existing 15d hook.
- §7 history for automatic actions → T4, T5, T7.
- §13 #10 daily reminder → T7. §13 #11 client id → T3.
- §14 #1 off by default → T7. §14 #3 notifications → T1, T3, T8, T9.
