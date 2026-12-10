# Leg 15b-2: API event consumer and dhcpd-ready gate — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task (Mooring: sonnet subagents, briefs per skill `mooring-brief`). Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The API subscribes to the helper's events socket, stores every
event (retention = lease history), streams it to the web UI, and keeps the
dhcpd-ready gate, which replaces the timestamp heuristic of `GET /v1/drift`'s
`dhcpd` block (B-123).

**Architecture:** Three new packages. `store` gets two tables. `dhcpsub`
runs the subscription loop: reconnect, store, fan out, feed the gate.
`dhcpgate` is the gate's state machine, with every input injected. `api`
gets two read endpoints and a new `dhcpd` block, plus SSE names. The
pipeline gets an `OnDeployStart` hook and driftwatch gets an `OnRecord`
hook, so the gate hears about deployments and drift. Nothing polls: the
gate re-checks only on an event, a deployment start or end, a drift record
or a (re)connection.

**Tech stack:** Go, ent + Atlas migrations (`go generate ./internal/store/...`),
modernc SQLite, `internal/events` hub, `internal/dhcpevent` client.

**Spec:** `docs/design/2026-12-08-dns-lifecycle-design.md` §4.5, §4.6, §11,
§12 C4, §13 #2 #5. Leg notes and rulings:
`docs/design/leg-15b-event-generator.md` §2 (15b-1..10) and §2b (15b-11..19).

## Global constraints

- Event JSON from the helper (15b-1, unchanged):
  `{"seq":N,"id":"<RFC3339Nano>-<16 hex>","type":"<type>","time":"<RFC3339Nano UTC>","source":"log|docker|publisher","ip":"","mac":"","name":"","line":"<masked, ≤512 bytes>","detail":{…}}`.
  A gap the server synthesises has `seq` 0. Gap reasons are
  `no-cursor|container-recreated|log-rotated|docker-events|spool-overflow|spool-reset`,
  and a gap's detail may also carry `after` and `first_seq`.
  `dhcpd-died.detail` = `{"exit_code":N}`, possibly with `"from_inspect":true`.
- Event types: `dhcpack`, `dhcprelease`, `decline`, `abandoned`, `no-free-leases`,
  `ddns-update`, `ddns-failure`, `dhcpd-started`, `dhcpd-config-error`,
  `dhcpd-died`, `gap`. Store any other type as given (forward
  compatible). Only these types move the gate.
- The consumer is idempotent. The event `id` is the primary key, and a
  duplicate id is ignored. The cursor (`after`) is the `seq` of the last
  event stored with `seq > 0`, written in the same transaction as that event.
- Retention: `MOORING_LEASE_HISTORY_DAYS` (default 90; 0 keeps all), applied
  by the event's `time` (design §12 C4: one setting).
- Gate reasons (closed): `deploying`, `dhcpd-died`, `dhcpd-config-error`,
  `not-running`, `drift`, `events-unavailable`, `unknown`. When open, the
  reason is `""`.
- Dan's rules: no silent failures (every disconnect, every failed store write
  and every gate change is logged); no polling; synthetic ids in URIs (the
  event id); no secrets (lines arrive masked and are masked again before
  they are stored).
- New env: `MOORING_HELPER_EVENTS_SOCKET` on the API. Compose sets
  `/run/mooring/events.sock`. Empty means the subscriber is off: a Warn at
  start, and the gate stays `events-unavailable`.

## Review focus

1. **Replay after an API outage:** hundreds of old events arrive at once.
   They are stored but neither published live nor allowed to move the gate
   (their source time is before the connection's start). Test in Task 2.
2. **A spool reset in the helper** (the volume was recreated): the next
   events have smaller seqs than the cursor. The cursor follows them down,
   and nothing is skipped. Test in Tasks 1 and 2.
3. **A dhcpd-started that arrives during a deployment** must not open the
   gate. Only the deployment's end re-check opens it. Test in Task 3.
4. **The helper is down** (the socket is missing): the subscriber backs off
   (1 s to 60 s), logs each failure, the gate shows `events-unavailable`,
   and the API stays up. Test in Task 2.
5. **`GET /v1/drift` on ns10 right after the upgrade:** no dhcpd-started
   event of the current dhcpd run is stored, so `stale` cannot be judged. The
   state comes from the gate alone and is never a false `stale` (B-123).
   Test in Task 4.

---

### Task 1: Event tables and store methods (`internal/store`)

**Files:**
- Create: `internal/store/ent/schema/dhcpevent.go`,
  `internal/store/ent/schema/eventcursor.go`, `internal/store/dhcpevents.go`,
  `internal/store/dhcpevents_test.go`.
- Generate: `internal/store/ent/...` (`go generate ./internal/store/ent`),
  `internal/store/migrations/0011_dhcp_events.sql` + `atlas.sum`
  (`go generate ./internal/store`).
- Modify: `internal/store/store.go` (the `DhcpEvent` and `DhcpEventQuery`
  types; the `Store` interface methods).

**Interfaces:**
- Produces (in `store`):
  ```go
  type DhcpEvent struct {
      ID string; Seq uint64; Type string; Time time.Time; Source, IP, MAC, Name, Line string
      Detail json.RawMessage; ReceivedAt time.Time
  }
  type DhcpEventQuery struct {
      Types []string; IP, MAC string; Since, Until time.Time // zero = unbounded; Since inclusive, Until exclusive
      BeforeTime time.Time; BeforeID string                  // page cursor: rows strictly older than (BeforeTime, BeforeID)
      Limit int                                              // 1..1000
  }
  DhcpEventRecord(ctx, e DhcpEvent) (stored bool, err error)  // insert unless id exists; if e.Seq > 0, cursor := e.Seq (also on a duplicate), one tx
  DhcpEventCursor(ctx) (uint64, error)                        // 0 when none
  DhcpEvents(ctx, q DhcpEventQuery) ([]DhcpEvent, error)      // newest first: time DESC, id DESC
  DhcpEventGet(ctx, id string) (DhcpEvent, error)             // ErrNotFound
  DhcpEventLatest(ctx, typ string, notBefore time.Time) (DhcpEvent, bool, error)
  DhcpEventsPrune(ctx, before time.Time) (int, error)         // deletes time < before
  ```
- Tables: `dhcp_events` (`id` text PK, `seq` integer, `type` text, `time`
  datetime, `source`, `ip`, `mac`, `name`, `line` text default '', `detail`
  json null, `received_at` datetime). Indexes: (`time`, `id`), (`type`, `time`),
  `ip`. Table `event_cursors` (`id` text PK = `"helper"`, `after` integer,
  `updated_at` datetime).

- [ ] Tests first (`dhcpevents_test.go`, real SQLite as in `leases_test.go`):
  - `TestDhcpEventRecordDuplicate`: the same id twice gives stored true, then
    false, with one row.
  - `TestDhcpEventCursorFollowsSeq`: record seqs 5, 6, then a gap with seq 0
    (the cursor stays 6), then seq 1 (spool reset: the cursor becomes 1).
  - `TestDhcpEventCursorOnDuplicate`: a duplicate with seq 9 still sets the
    cursor to 9.
  - `TestDhcpEventsQuery`: covers the type filter (two types), ip, the
    since/until bounds, newest-first order, the tie on equal time broken by
    id desc, paging with BeforeTime/BeforeID across 3 pages, and that a
    Limit of 0 or 1001 is an error.
  - `TestDhcpEventLatest`: returns the newest of a type with time ≥
    notBefore, and false when there is none.
  - `TestDhcpEventsPrune`: deletes by `time`, returns the count, leaves the
    cursor untouched.
  - `TestMigrations` (existing) still passes with 0011.
- [ ] Implement. Write the schema, run both `go generate` steps, then write
  the methods on `*SQLite`. `DhcpEventRecord` uses the existing `s.tx`.
- [ ] `scripts/gate.sh` → `gate: green`. Commit
  `store: dhcp events and cursor tables (leg 15b-2)`.

### Task 2: Subscriber (`internal/dhcpsub`, small change in `internal/dhcpevent`)

**Files:**
- Modify: `internal/dhcpevent/client.go`. Add
  `SubscribeNotify(ctx, socket string, after uint64, connected func(), fn func(Event) error) error`.
  `connected` is called once the subscribe line is written. `Subscribe`
  becomes `SubscribeNotify(..., nil, fn)`.
- Create: `internal/dhcpsub/sub.go`, `internal/dhcpsub/sub_test.go`.

**Interfaces:**
- Consumes: the Task 1 store methods, and `dhcpevent.Server`/`Spool` (real
  ones in tests).
- Produces:
  ```go
  type Recorder interface {
      DhcpEventRecord(context.Context, store.DhcpEvent) (bool, error)
      DhcpEventCursor(context.Context) (uint64, error)
  }
  type Gate interface { Connected(ctx context.Context, at time.Time); Disconnected(); Event(ctx context.Context, e dhcpevent.Event) }
  type Subscriber struct {
      Socket string; Store Recorder; Gate Gate; Hub *events.Hub; Log *slog.Logger
      Now func() time.Time // nil: time.Now
  }
  func (s *Subscriber) Run(ctx context.Context) error // until ctx done; returns nil then
  func (s *Subscriber) Status() Status
  type Status struct { Connected bool; Since time.Time; LastEventAt time.Time; LastError string }
  ```
- Behaviour:
  - **Connecting:** read the cursor, then `SubscribeNotify`. On
    `connected`, record `basis = Now()`, then call `Gate.Connected(ctx, basis)`.
  - **For each event:**
    - Mask `Line` and `Name` again with `helperproto.Mask`, then store it.
    - A failed store write is logged at Error and returned. The connection
      then ends and is retried, and the cursor has not moved, so the event
      is replayed.
    - If it was stored and `e.Time` is not before `basis`, publish
      `events.Event{Name: "dhcp-event", Data: <view>}`. The view is the event
      JSON with `received_at` added.
    - Then call `Gate.Event`. The gate itself ignores events before `basis`.
  - **When a connection ends:** call `Gate.Disconnected()` and log at Warn
    with the error. Back off 1 s, doubling to 60 s. The back-off resets
    after a connection that stayed up 5 minutes or delivered an event.
  - **Package vars for tests:** `backoffMin`, `backoffMax`.

- [ ] Tests first. Each starts a real `dhcpevent.Server` on a temp socket
  with a temp `Spool`, and uses a fake Recorder and a fake Gate:
  - `TestReplayStoredNotPublished`: 3 old events in the spool, then 1
    appended after the connection. All 4 are stored; the hub gets only the
    new one. The gate's `Connected` precedes its `Event` calls.
  - `TestResumeFromCursor`: the cursor is 2, so only seq 3.. are recorded.
  - `TestSpoolResetFollowed`: the cursor is 50 and the spool holds 1..3. The
    `spool-reset` gap (seq 0) is stored, then 1..3.
  - `TestStoreErrorRetries`: the first record fails. The error is logged
    and the connection is retried; the event is stored once it succeeds.
    The cursor is unchanged in between.
  - `TestHelperDown`: no socket. `Disconnected` is called and
    `Status().LastError` is set. Each retry is logged; use short back-off
    vars. Run returns nil on ctx cancel.
  - `TestSubscribeNotifyConnected` (in `dhcpevent`): `connected` is called
    before the first event and also on an empty spool.
- [ ] Implement. Run `scripts/gate.sh` (its auto-rule runs the dhcpd step
  for `internal/dhcpevent`). Commit
  `dhcpsub: subscribe, store and stream helper events (leg 15b-2)`.

### Task 3: The dhcpd-ready gate (`internal/dhcpgate`) and its hooks

**Files:**
- Create: `internal/dhcpgate/gate.go`, `internal/dhcpgate/gate_test.go`.
- Modify: `internal/draft/deploy.go`. Add
  `OnDeployStart(f func())`, registered like `OnDeployEnd` and called
  synchronously right after each successful `deploying.CompareAndSwap(false, true)`.
- Modify: `internal/driftwatch/driftwatch.go`. Add the `Checker.OnRecord
  func(store.DriftEvent)` field, called after a record is stored, before
  the hub publish.

**Interfaces:**
- Produces:
  ```go
  type Reason string // consts: Deploying "deploying", Died "dhcpd-died", ConfigError "dhcpd-config-error",
                     // NotRunning "not-running", Drift "drift", EventsUnavailable "events-unavailable", Unknown "unknown"
  type State struct { Open bool; Reason Reason; Since time.Time; CheckedAt time.Time }
  type Inputs struct {
      Status         func(context.Context) (*helperproto.TargetStatus, error)
      DriftKind      func(context.Context) (store.DriftKind, bool, error) // false: no record yet
      LastDeployment func(context.Context) (store.Deployment, bool, error) // latest applied, not record-only
      Deploying      func() bool
      Now            func() time.Time
      OnChange       func(State) // called on every Open/Reason change, outside the lock
      Log            *slog.Logger
  }
  func New(in Inputs) *Gate        // starts closed, events-unavailable
  func (g *Gate) State() State
  func (g *Gate) Connected(ctx context.Context, at time.Time) // basis = at; check
  func (g *Gate) Disconnected()                                // closed, events-unavailable
  func (g *Gate) Event(ctx context.Context, e dhcpevent.Event) // ignored if e.Time < basis
  func (g *Gate) DeployStarted()                               // closed, deploying
  func (g *Gate) Recheck(ctx context.Context)                  // deployment end, drift record
  ```
- **Check** (design §13 #5): the gate is open iff all of these hold:
  - connected
  - `!Deploying()`
  - `Status` running
  - drift kind none, `clear` or `reformatted`
  - with a last deployment: dhcpd's `StartedAt` is after that deployment's
    `Started`

  Otherwise it is closed. The first failing condition gives the reason:
  deploying, then not-running (`Status` error or not running gives
  `unknown` or `not-running`), then drift, then `unknown`.
- **Events:**
  - `dhcpd-started` → check.
  - `dhcpd-died` → closed `dhcpd-died`.
  - `dhcpd-config-error` → closed `dhcpd-config-error`.
  - `gap` → check.
  - Any other type does nothing.
- Every change is logged at Info: `"dhcpd gate"` with `open`, `reason` and
  `cause` (the event type or the hook).

- [ ] Tests first, with fake Inputs and a fixed clock:
  - `TestStartClosed`: before `Connected` the state is closed with
    events-unavailable.
  - `TestConnectedOpens`: running, drift clear, and started after the last
    deployment → open.
  - `TestStartedBeforeDeployment`: StartedAt < deployment Started → closed
    `unknown`.
  - `TestDiedClosesStartedReopens`: died → closed with dhcpd-died, then
    started → open.
  - `TestConfigError`.
  - `TestDeployWindow`: DeployStarted → closed deploying. A dhcpd-started
    during the deployment (Deploying true) stays closed. After Recheck with
    Deploying false and a later StartedAt → open.
  - `TestDriftCloses`: Recheck with kind drift → closed drift; then
    reformatted → open.
  - `TestOldEventIgnored`: died with Time < basis does not change the state.
  - `TestStatusError`: → closed unknown, logged.
  - `TestOnChangeOnlyOnChange`: two identical checks give one OnChange call.
  - `draft`: `TestOnDeployStartCalled` (a successful Deploy calls it once;
    one refused with ErrDeploymentRunning does not).
  - `driftwatch`: `TestOnRecordCalled` (it is called for a stored record
    and not for an unchanged one).
- [ ] Implement. Run `scripts/gate.sh`. Commit
  `dhcpgate: dhcpd-ready gate; deploy and drift hooks (leg 15b-2)`.

### Task 4: HTTP: event list, the `dhcpd` block, SSE, retention, OpenAPI (`internal/api`)

**Files:**
- Create: `internal/api/dhcpevents.go`, `internal/api/dhcpevents_test.go`.
- Modify:
  - `internal/api/dhcpdload.go` and its test: the new `dhcpd` block, with
    `dhcpdStartGrace` removed.
  - `internal/api/deployments.go:517`: `driftView` uses it.
  - `internal/api/server.go`: `Config.HelperEventsSocket`;
    `Server.SetEventSources(g *dhcpgate.Gate, sub *dhcpsub.Subscriber)`;
    routes.
  - `internal/api/leases.go`: retention, where the lease-history prune runs,
    also calls `DhcpEventsPrune` with the same cut and logs
    `"dhcp events pruned"`.
  - `internal/api/openapi.json`.

**Interfaces:**
- **`GET /v1/dhcp-events`**
  - Query: `type` (repeatable, each one of the 11 types), `ip`, `mac`,
    `since`, `until` (RFC 3339), `limit` (1..1000, default 100), `before`
    (an opaque cursor returned as `next`).
  - Answers 200
    `{"items":[<event view>],"next":"<cursor or empty>","subscriber":{"connected":bool,"since":"…","last_event_at":"…","last_error":"…"}}`.
  - Event view = the event JSON plus `received_at`.
  - Bad values are 400 with these codes:
    - `invalid_type`: an unknown type
    - `invalid_since` / `invalid_until`
    - `invalid_range`: a limit outside 1..1000
    - `invalid_cursor`: a `before` that does not decode
  - The cursor is base64url of `<time RFC3339Nano>|<id>`.
- **`GET /v1/dhcp-events/{id}`** answers 200 with the event view, or 404
  `not_found`.
- **Auth:** both routes use the same auth as `GET /v1/leases`. A
  leases-scoped token is refused, as on every route but `PUT /v1/leases`.
- **`GET /v1/drift` `dhcpd` block:**
  `{"state","started_at","file_changed_at","loaded_at","gate":{"open","reason","since"}}`.
  - `loaded_at` is the time of the latest stored `dhcpd-started` event with
    time ≥ the container's `StartedAt`, or `""`.
  - `state`:
    - `not_running`: the helper says not running.
    - `stale`: `loaded_at` is set and `file_changed_at` is after it (no grace).
    - `loaded`: the gate is open.
    - `unknown`: otherwise.
  - Keep the existing keys and the meaning of each state.
- **SSE** (`GET /v1/events`):
  - `dhcp-event` (published by `dhcpsub`).
  - `dhcpd-gate` with `{"open","reason","since"}`, from `OnChange`, which
    also calls the existing `publishDhcpd()`.

- [ ] Tests first:
  - `TestDhcpEventsList`: every filter, paging through `next`, and each 400
    code.
  - `TestDhcpEventGet`: 200, and 404 for an unknown id.
  - `TestDhcpEventsLeasesTokenRefused`.
  - `TestDhcpdBlockNoStartEvent`: no started event, file changed after
    StartedAt + 3 s, gate open → `loaded`, never `stale` (the B-123 case).
  - `TestDhcpdBlockStale`: started event at T, file changed at T + 1 s →
    `stale`.
  - `TestDhcpdBlockGateClosed`: died → `unknown` with
    `gate.reason` `dhcpd-died`.
  - `TestDhcpEventsPruned`: the prune runs with the lease-history days.
  - `TestOpenAPIRoutes` (existing) covers both new routes.
- [ ] Implement. Run `scripts/gate.sh`. Commit
  `api: dhcp events, gate-based dhcpd block, SSE (leg 15b-2)`.

### Task 5: Wiring, compose, README, e2e

**Files:**
- Modify: `cmd/mooring-api/main.go`.
  - Read `MOORING_HELPER_EVENTS_SOCKET` in `LoadConfig` (server.go).
  - Build the Gate. Its inputs:
    - `Status`: `helperproto.Call` OpStatus with a 3 s timeout.
    - `DriftKind`: `store.DriftCurrent`.
    - `LastDeployment`: the newest applied, non-record-only row of
      `DeploymentList`.
    - `Deploying`: `pipeline.Deploying`.
  - Register the hooks: `pipeline.OnDeployStart(g.DeployStarted)`,
    `pipeline.OnDeployEnd(func(string){ g.Recheck(ctx) })` and
    driftwatch's `OnRecord` calling `g.Recheck`.
  - Start `Subscriber.Run` in a goroutine that is stopped and waited for on
    shutdown. With the socket empty: a Warn log, and the subscriber is not
    started.
- Modify: `deploy/compose.yml`, mooring-api environment:
  `MOORING_HELPER_EVENTS_SOCKET: /run/mooring/events.sock`.
- Modify: `deploy/README.md`.
  - §1: the API reads events.sock.
  - New §11 subsection "Upgrade to leg 15b-2": copy the compose.yml, no
    `.env` change, deliver, `up -d`. Checks:
    - `GET /v1/dhcp-events?limit=5` lists the helper's events.
    - `GET /v1/drift` `dhcpd.gate.open` is true while dhcpd runs, drift is
      false and no deployment is running.
    - `dhcpd.state` may stay `loaded` with an empty `loaded_at` until
      dhcpd's next start.
  - Rollback as in §11.
- Modify: `deploy/e2e/` (the compose stack test, pattern
  `helper_events_test.go`). Add `TestAPIEventsEndToEnd`:
  1. Stack up, then `docker restart` the dhcpd target.
  2. Poll GET /v1/dhcp-events, bounded at 60 s (a test-side wait, not
     product polling). The list contains a `dhcpd-started` with time after
     the restart.
  3. `dhcpd.gate.open` is true.
  4. `docker stop` the target, then `gate.reason` is `dhcpd-died` within
     30 s.
  5. Start it again, then the gate is open.

- [ ] Tests first:
  - `TestLoadConfigEventsSocket`.
  - `cmd/mooring-api`: `TestNoEventsSocketWarns`.
  - The e2e test above.
- [ ] Implement. Run
  `MOORING_DHCPD=1 DOCKER_CONTEXT=default scripts/gate.sh` and
  `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e/ -run 'TestAPIEventsEndToEnd|TestCompose'`.
  Commit `api: wire events subscriber and gate; compose, README, e2e (leg 15b-2)`.
