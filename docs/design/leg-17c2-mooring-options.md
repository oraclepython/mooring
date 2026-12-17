# Leg 17c2: Settings › Mooring (Mooring options), host-managed values, Account — notes

Status: **done 2026-12-17**: merged (PR #85, 526ca63) and deployed to ns10 at 526ca63 on Dan's go (backup `data.bak-bd3778d`).
Design: [`2026-12-12-ui-redesign-design.md`](2026-12-12-ui-redesign-design.md) (§2 G2, G9; §4.4
last point, §4.5; §6 row 17c). Split from 17c1: [`leg-17c1-settings-dhcp.md`](leg-17c1-settings-dhcp.md) §1.
Plan: [`../plans/leg-17c2-mooring-options.md`](../plans/leg-17c2-mooring-options.md).
Backlog: B-166. Branch `leg/17c2-mooring-options` from main f48b2bc.

## 1. Scope

| Part | Backend | UI |
| --- | --- | --- |
| Mooring options | one settings store, `GET/PATCH /v1/settings/mooring`, the first set (§4.5), each wired so a saved value takes effect without a restart | Settings › Mooring: Interface · Sessions · Drift & deploy · Lifecycle & DNS clean-up · Retention |
| Host-managed | `GET /v1/settings/host`, read-only, never secrets | Settings › Mooring › Host-managed |
| Account | `GET /v1/tokens`, read-only | Settings › Account |

Out of scope: the second set (§4.5: settings of separate processes); 17d/17e; the B-169/B-171/
B-172/B-173 minors; creating or deleting tokens from the UI (stays `mooring-api token …`).

## 2. Rulings (Claude's calls, open to Dan's correction)

1. **The first set**, its API names, defaults and ranges. Ranges are today's environment
   ranges where one exists; the others are new and marked *(new)*.

   | Section | Field | Default | Range | Today |
   | --- | --- | --- | --- | --- |
   | Interface | `impact_notes` | `true` | bool | always on (17c1) |
   | Interface | `page_size` | `25` | 10, 25, 50, 100, 200 *(new)* | UI constant (`listquery.ts`) |
   | Interface | `time_display` | `local` | `local`, `utc` *(new)* | browser local |
   | Sessions | `session_idle_minutes` | `30` | 5..480 *(new)* | `store.SessionIdle` |
   | Sessions | `session_max_hours` | `12` | 1..168, ≥ idle *(new)* | `store.SessionMax` |
   | Drift & deploy | `drift_safety_poll` | `true` | bool | `MOORING_DRIFT_SAFETY_POLL` |
   | Drift & deploy | `drift_safety_poll_seconds` | `60` | 60..120 | `MOORING_DRIFT_SAFETY_POLL_S` |
   | Drift & deploy | `restart_wait_seconds` | `30` | 5..300 *(new; today any ≥ 0)* | `MOORING_RESTART_WAIT_S` |
   | Drift & deploy | `leases_stale_minutes` | `12` | 5..120 *(new)* | `leasesgrid.go` `staleAfter` |
   | Lifecycle & DNS | `dns_writes` | `false` | bool | `MOORING_DNS_WRITES` |
   | Lifecycle & DNS | `dns_sweep_hours` | `24` | 1..168 | `MOORING_DNS_SWEEP_HOURS` |
   | Retention | `history_days` | `180` | 30..3650 | `MOORING_HISTORY_DAYS` |
   | Retention | `lease_history_days` | `90` | 0 (keep all) or 1..3650 *(new upper bound)* | `MOORING_LEASE_HISTORY_DAYS` |
   | Retention | `audit_retention_days` | `365` | 0 (keep all) or 1..3650 *(new upper bound)* | `MOORING_AUDIT_RETENTION_DAYS` |
   | Retention | `audit_prune_hours` | `24` | 1..168 *(new)* | `audit_agg.go` `auditPruneEvery` |

   Host lifecycle stays on its own page and store (`/v1/settings/lifecycle`, leg 15e); the
   Lifecycle & DNS section links to it.
2. **Ready settle moves to the second set.** §4.5 lists it in the first set, but it is the
   helper's own `MOORING_READY_SETTLE_S`; the API only mirrors it to size its contexts.
   Changing the API's copy alone would make them disagree. It stays host-managed (shown
   read-only) until the second set.
3. **Store.** One row, typed columns (the `LifecycleSetting` pattern, `internal/store/lifecycle.go`
   `LifecycleSettingsGet/Put`): `MooringSettingsGet/Put(ctx, in, ifVersion)`, version ETag,
   `ErrStale`. No row = version 0.
4. **Environment as the initial value.** Without a row, `GET` answers the values from the
   environment (as `api.LoadConfig` parses them today), else the defaults; each field carries
   `origin: default | environment | saved`. The first `PATCH` stores every field (the
   environment's values included); from then on the row wins. At start, a variable that is set
   and differs from the saved value is logged once as WARN "MOORING_X is ignored: the saved
   Mooring setting is used" (never a value that could be a secret; none of these are).
5. **API.** `GET /v1/settings/mooring` → `{settings, origin, version}`, `ETag`.
   `PATCH /v1/settings/mooring` with `If-Match`, `?dry_run=`, strict JSON of optional fields;
   422 `invalid_setting` per bad field (as `validateLifecycleSettings`); 412 on a stale ETag.
   A stored change writes a history entry (`Cause "settings"`, entity `settings=mooring`, kind
   `mooring-settings`, before/after), a notification `mooring-settings-changed`, and the SSE
   event `mooring-settings` `{version}`. A `leases`-scope token gets 403 as on every other
   route; reads are open to any full session.
6. **Takes effect without a restart (no polling, Dan's rule).** `api.Server` holds the current
   settings in an `atomic.Pointer` filled at start and replaced after a stored `PATCH`; every
   consumer reads it at use time:
   - sessions: `store.SessionCheck` takes idle and max as arguments (the constants go); a
     shorter value applies to existing sessions at their next request;
   - restart wait: the deployer and `DeployBudget` read it per deployment;
   - leases stale threshold, retention days: read per call/prune;
   - DNS writes: `dnsrec.Runner.Writes` becomes `func() bool`;
   - timed loops (drift safety poll, DNS sweep, audit prune) get a change signal: the server
     publishes on a `chan struct{}` (non-blocking, cap 1) after each stored change and each loop
     resets its ticker; `filewatch.Options.SafetyPoll` gains `SafetyPollFn func() time.Duration`
     plus `Reset <-chan struct{}`.
   Turning `dns_writes` on is a real change to the zones; the UI asks for confirmation and the
   dry run says so.
7. **Host-managed.** `GET /v1/settings/host` → `{listen, data_dir, config_file, helper_socket,
   helper_events_socket, leases_socket, tls_hosts, allowed_origins, trusted_proxies, profile,
   dns_port, helper_timeout_seconds, ready_settle_seconds, target_stop_seconds}` from `Config`;
   each with the variable that sets it. No token, key, secret or file content. A test asserts
   the response contains nothing from the TSIG fixture.
8. **Account.** `GET /v1/tokens` → `{items: [{id, scope, created_at, current}]}` from
   `store.TokenList` (`current`: the caller's token, also for a cookie session). Read-only; the
   page says how to create or delete one (`mooring-api token …`).
9. **UI.** Settings tabs become DHCP server · Mooring · Host lifecycle · Account. Settings ›
   Mooring is one page per section (`/settings/mooring/<section>`), a form per section with
   Save (dry run first, then the change), the field's origin shown as a chip, the ranges from
   the API's 422 messages. The Interface values drive the UI at once: the `impact_notes`
   switch hides the notes on Settings › DHCP server; `page_size` is the default `limit` of every
   list (an explicit `?limit=` in the URL still wins); `time_display` drives the shared time
   formatter. The UI refreshes the settings on the `mooring-settings` event.
10. **Tests.** Go: store round-trip and `ErrStale`; API GET/PATCH/dry run/412/422/origin; each
    consumer takes a new value without restart (session idle, DNS writes, safety-poll reset,
    restart wait in `DeployBudget`); host response has no secret. vitest: the pages, the
    Interface switches. Playwright: change `page_size` and see a list use it; switch off impact
    notes and see them gone.

## 3. Dan's answers

The three open points (the new ranges of ruling 1; ready settle in the second set; `dns_writes`
editable in the UI) were approved as proposed with the plan, 2026-12-13 (§7 entry 2).

## 4. Progress

Done; see §5. The SDD ledger (`.superpowers/sdd/leg-17c2-mooring-options/`) was scratch.

## 5. Results

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1 | Store: `mooring_settings` (migration 0015), `MooringSettingsGet/Put`; `SessionCheck` takes idle and max | 4bc4a37 | controller, clean (resumed from the 2026-12-13 stash) |
| 2 | API: `GET/PATCH /v1/settings/mooring` (If-Match, dry run, 422s, DNS warning, history cause `settings`, notification, SSE), `GET /v1/settings/host`, `GET /v1/tokens`; `LoadMooringSettings` seeds from `MOORING_*`, clamps, warns | 5cf8b6a, fba1c05 | controller; host test strengthened |
| 3 | Live effect: values read at use; DNS sweep, drift safety poll, audit prune reset by `OnMooringSettings` hooks; `dnsrec.Runner.Writes` a func; `writes_off` names the setting | 57d4a11, 2b9e41e | controller, full diff |
| 4a | UI: Settings › Mooring sections, Account, four Settings tabs, `mooring` store | 0594079, f15ab35 | controller; empty save sent nothing |
| 4b | UI: impact notes switch, default page size, local/UTC time (`fmtTime`) | 923031e, 51d631c | controller; impact fetched once |
| 5 | e2e `web/e2e/settings-mooring.spec.ts` (4 specs) | 356b45c | controller ran e2e: 13 passed, 2 skipped (ns10-profile ranges specs) |
| Final | Whole-branch review (sonnet): 0 important, 6 minor; fixed: no-op PATCH stores nothing, emptied number field refused | 5d54ff3, 6aff4ce | — |

Deployed 2026-12-17: images api dd468e7d…, helper 5e5be234…, leases 1e2af51a…; drift false;
latest deployment unchanged; settings version 0 with `dns_writes` on from the environment.
Dispatches: sonnet 7, opus 0; review-fix rounds 0 (controller fixed small findings itself).

## 6. Notes for later legs

- Second set (helper timeout, ready settle, target stop, leases debounce and safety net):
  the API hands the values to the helper and mooring-leases.
- Deferred minors: B-174 (listed there). Accepted as is: another browser's save resets an open
  form (a stale save gets 412 anyway); raising session limits extends live sessions.
- B-162 (lifecycle settings: a save with no changes logs as a change) has the same shape as the
  fix here (`after == before` stores nothing); N4 can copy it.

## 7. Decision log

1. Leg start, 2026-12-13, Dan: "resume leg 17c2"; notes and plan written.
2. Plan, 2026-12-13, Dan: "approved, proceed"; the §3 points stand as proposed (the new
   ranges of ruling 1, ready settle in the second set, `dns_writes` editable in the UI behind a
   dry run and a confirmation).
3. 2026-12-13, Dan: "stop work", then "record progress so it could be resumed in a few days".
4. 2026-12-17, Dan: "yes please" (resume); tasks 1–5 run, PR #85 opened.
5. Task 1, 2026-12-17, Claude's call: kept the stashed WIP (matched the brief, gate green) rather than re-running task 1.
6. Task 2/3, 2026-12-13, Claude's call: the settings-change signal is a list of hooks (`OnMooringSettings`), not one channel, as several loops need it.
7. Task 2, 2026-12-13, Claude's call: environment values outside the new ranges are clamped at load with a WARN, so a later PATCH never fails on an untouched field.
8. Task 2, 2026-12-13, Claude's call: history cause `settings` added to the history filter.
9. Final review, 2026-12-17, Claude's call: a PATCH that changes nothing stores nothing (no version, history, notification or hook); the UI refuses an emptied number field instead of sending 0.
10. 2026-12-17, Dan: "merge deploy": PR #85 merged (526ca63) and deployed to ns10.
