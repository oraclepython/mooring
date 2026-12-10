# Leg 15b-3: web events, dhcpd restart, small carries — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`). Steps use checkbox (`- [ ]`) syntax.

**Goal:** The web UI shows the dhcpd-ready gate, lists and streams dhcpd's
events, and alerts live on DDNS failures (B-051). A restart button restarts
dhcpd through the API and reports "restarted and loaded" or the config
problems (B-124). The ranges panel refreshes itself (B-121). Two small Go
carries are included: B-125 and B-116.

**Architecture:**
- **Restart.** A restart is a pipeline operation, exclusive with
  deployments: `Pipeline.Restart`, using the helper's existing `restart` and
  `wait-ready` ops. Its start and end hooks drive the gate, as a deployment's
  do.
- **Web.** The web reuses the one EventSource (`stores/drift.ts`): new
  listeners for `dhcp-event` and `dhcpd-gate`. Nothing polls.

**Tech stack:** Go (internal/api, internal/draft, internal/profile/ns10,
internal/filewatch); Svelte 5 + TypeScript (web/), vitest; OpenAPI → `web/src/lib/api/schema.d.ts`.

**Spec:** `docs/design/2026-12-08-dns-lifecycle-design.md` §4.6 (B-124,
B-051), `docs/design/2026-12-03-frontend-design.md`, backlog rows B-051,
B-116, B-121, B-124, B-125. Rulings: `docs/design/leg-15b-event-generator.md` §2c.

## Global constraints

- Dan's rules:
  - No silent failures: every error is shown or logged.
  - No polling: the web updates from SSE, and reads once on open and on reconnect.
  - Synthetic ids in URIs.
  - No secrets: output is masked.
  - A restart sits behind a confirm (B-124: "a restart button (helper restart op, audited, behind a confirm)").
- `POST /v1/dhcpd/restart`, with no body and no If-Match. Answers:
  - 200 `{"result":"loaded","restarted_at":"<RFC3339Nano>"}`
  - 409 `deployment_running`: a deployment or another restart is running
  - 503 `helper_unavailable`
  - 502 `dhcpd_not_ready`, with `{"result":"not_ready","restarted_at":…,"problems":["<masked line>",…]}`, at most 20 lines from `dhcpd -t` on the live file
  - 504 `helper_timeout` if the helper does not answer

  It is audited like every write. In `.claude/skills/mooring-api/moor.sh`, add it to the routes that need `--go`.
- SSE names, from 15b-2: `dhcp-event` (the event view), `dhcpd-gate`
  `{open,reason,since}`, and `dhcpd` (re-read GET /v1/drift).
- Event types: `dhcpack`, `dhcprelease`, `decline`, `abandoned`, `no-free-leases`,
  `ddns-update`, `ddns-failure`, `dhcpd-started`, `dhcpd-config-error`,
  `dhcpd-died`, `gap`.
- Gate reasons: `deploying`, `dhcpd-died`, `dhcpd-config-error`, `not-running`,
  `drift`, `events-unavailable`, `unknown`.
- Web copy is plain sentences, the style of `DraftBar.svelte`.

## Review focus

1. **Restart during a deployment:** 409, with nothing restarted. A deployment
   during a restart is refused with `ErrDeploymentRunning`, as today. Tests in
   Task 2.
2. **Restart with a config that dhcpd refuses** (hand edit): 502 with the
   masked `dhcpd -t` lines. The web shows them, and the gate shows its reason.
   Tests in Tasks 2 and 3.
3. **The SSE connection drops and reconnects:** the events page and the
   bands re-read once on `onopen`, with no duplicate rows (keyed by event
   id). Test in Task 4.
4. **A burst of `ddns-failure` events:** one band with a count, not one per
   event. It dismisses until the next new failure. Test in Task 4.
5. **The ranges panel mid-stage when a drift event arrives:** no reload
   while a Stage request runs. It reloads after the stage. Test in Task 5.

---

### Task 1: B-125 C3 message names where; B-116 filewatch `Rearmed` refreshes `last` (Go)

**Files:**
- `internal/profile/ns10/checks.go:355-368`, `checks_test.go`.
- `internal/filewatch/run.go` (the re-arm path), `run_test.go`.

- **B-125:** the `ns10-C3` messages name the subnet key and the first and last
  overlapping address:
  - pool or subnet range: `"pool or subnet range <low>–<high> overlaps the <kind> range <first>–<last> of subnet <key> at <ovFirst>–<ovLast>"`
  - static/reservation: `"static range <a>–<b> and reservation range <c>–<d> of subnet <key> overlap at <ovFirst>–<ovLast>"`

  Here `ovFirst` = max of the lows and `ovLast` = min of the highs. The
  Stage and batch-check answers carry the same message, because they use
  these findings.
  Test: `TestC3NamesOverlap`, with both message forms and exact strings.
- **B-116:** after a re-arm, `last` is set to the file's current Stat, so the
  next safety-poll tick does not call `Changed` again.
  Test: `TestRearmRefreshesLast` (a re-arm followed by one tick gives no
  extra `Changed`).
- Gate: `scripts/gate.sh`. Commit `profile, filewatch: C3 names the overlap; re-arm refreshes last (leg 15b-3)`.

### Task 2: `POST /v1/dhcpd/restart` (internal/draft, internal/api, OpenAPI, moor.sh)

**Files:**
- `internal/draft/deploy.go`: `Pipeline.Restart`.
- `internal/api/dhcpdrestart.go` and its test.
- `internal/api/openapi.json`, `web/src/lib/api/schema.d.ts` (regenerated).
- `.claude/skills/mooring-api/moor.sh`: the `gated()` list, plus a usage line.

**Interfaces:**
- `func (p *Pipeline) Restart(ctx context.Context, d *deploy.Deployer) (RestartResult, error)`.
  It takes the same `deploying` CAS as Deploy: `ErrDeploymentRunning` if
  that fails. The start hooks run after the CAS, the end hooks
  (`endDeploy`) run at the end.
  - It calls `d.Helper.Restart`, then `d.Helper.WaitReady(since, restartWait)`.
  - On a WaitReady failure, it calls `d.Helper.Test(ctx, <live file base name>)`
    and returns the masked output lines (`deploy.Mask`, at most 20) in
    `RestartResult.Problems`, with `Ready false`.
  - `RestartResult{RestartedAt time.Time; Ready bool; Problems []string}`.
  - Use the deployer's existing fields for the helper, the restart wait and
    the secrets used for masking. Read `deploy.Deployer` for them.
- The handler is registered in `RegisterDeployments(helper)`, and the answers
  are those in the Global constraints. With no helper: 503, as deployments
  answer. It calls `publishDhcpd()` after the restart.
- Tests first:
  - `TestRestartLoaded`
  - `TestRestartNotReadyProblems` (masked: a secret in the fake Test output
    is replaced)
  - `TestRestartWhileDeploying409`
  - `TestDeployWhileRestarting` (refused)
  - `TestRestartHooks` (start and end hooks each called once)
  - `TestRestartNoHelper503`
  - `TestRestartAudited`
  - the OpenAPI route test.
- Gate: `scripts/gate.sh --web`. Commit `api: POST /v1/dhcpd/restart (leg 15b-3, B-124)`.

### Task 3: Web — gate and restart in the bands (`stores/drift.ts`, `DraftBar.svelte`, drift page)

**Files:**
- `web/src/lib/stores/drift.ts`:
  - The `DhcpdLoad` type gains `loaded_at` and `gate`.
  - Add a listener for `dhcpd-gate`, which calls `refreshDrift()`.
- `web/src/lib/components/DraftBar.svelte` and its test (new, if none exists).
- `web/src/lib/components/RestartDhcpd.svelte` and its test.
- `web/src/routes/drift/+page.svelte`.

**Behaviour:**
- **Bands:**
  - The existing `stale` and `not_running` bands get a "Restart dhcpd"
    button (`RestartDhcpd`).
  - A new band shows when the gate is closed for a reason other than
    `deploying`, `drift` (the drift band covers it) or `events-unavailable`:
    "dhcpd is not ready: <reason in words>", with the button.
  - `events-unavailable` gets its own band: "Mooring cannot see dhcpd's
    events (helper events socket); the gate is closed."
- **`RestartDhcpd`:**
  - Use the existing `Confirm.svelte`. Text: "Restart isc-dhcpd on ns10?
    DHCP stops for a few seconds and dhcpd loads dhcpd.conf as it is now."
  - Then `api.POST('/v1/dhcpd/restart')`. The button is disabled while the
    request runs.
  - Results:
    - 200: "dhcpd restarted and loaded the config."
    - 502: "dhcpd did not come back:" followed by `ProblemList` of the problems.
    - 409, 503, 504: the problem message, through the existing error display.
- **Drift page:** a "dhcpd" section with the state, `loaded_at`, the gate
  (open or closed, with the reason) and `RestartDhcpd`.
- Tests (vitest, pattern `DraftBar.test.ts` / `drift.test.ts`):
  - The band for each reason.
  - Confirm then POST.
  - The 200 and 502 renderings.
  - The button disabled while the request runs.
  - The `dhcpd-gate` SSE event triggers `refreshDrift`.
- Gate: `scripts/gate.sh --web`. Commit `web: dhcpd gate bands and restart button (leg 15b-3, B-124)`.

### Task 4: Web — events page and live DDNS failures (B-051)

**Files:**
- `web/src/lib/stores/events.ts` and its test.
- `web/src/routes/events/+page.svelte` and its test.
- `web/src/lib/components/Sidebar.svelte`: an "Events" item after "Drift".
- `web/src/lib/stores/drift.ts`: the EventSource also dispatches
  `dhcp-event` to the events store.
- `DraftBar.svelte`: the DDNS band.

**Behaviour:**
- **Events store:**
  - `events` is a writable list keyed by `id`, newest first.
  - `loadEvents(filter)`: GET `/v1/dhcp-events` with `type[]`, `ip`, `mac`
    and `limit` 100. `loadMore()` uses `next`.
  - `onDhcpEvent(e)` prepends the event if it matches the current filter and
    its id is new.
  - On SSE `onopen`, it re-reads the first page and merges by id.
- **Page:**
  - Filters: a type multi-select (the 11 types), plus IP and MAC.
  - A table with time (local), type, IP, MAC, name and line. Gap rows show
    their start–end and reason from `detail`.
  - "Load more" while `next` is set.
  - Errors are shown.
- **DDNS band (B-051):**
  - Each live `ddns-failure` increments an unseen counter and remembers the
    latest.
  - The band reads: "DNS update failed for <name or ip> at <hh:mm> (<n>
    failures) — Events", with "Dismiss". Dismiss resets the counter until
    the next failure.
  - It is driven only by live SSE events, not by the first page.
- Tests:
  - Filter query building.
  - Paging.
  - No duplicate on SSE plus reload.
  - Filtered-out live events are not added.
  - A burst of 5 failures gives one band with a count of 5.
  - Dismiss.
  - The sidebar item.
- Gate: `scripts/gate.sh --web`. Commit `web: events page and live DDNS failure band (leg 15b-3, B-051)`.

### Task 5: Web — ranges panel refresh (B-121); e2e restart

**Files:**
- `web/src/lib/components/RangesPanel.svelte` and its test.
- `deploy/e2e/` (a new `TestAPIRestartEndToEnd`, pattern `drift_test.go`).

- **B-121:** `RangesPanel` reloads when a `drift` event arrives (`onDrift`)
  and when the `draft` store's numbers change.
  - While `staging` is true it does not reload. It reloads once the stage
    ends, if an event came meanwhile.
  - It unsubscribes on destroy.
- Tests:
  - A drift event triggers a reload.
  - A draft change triggers a reload.
  - An event during staging defers the reload.
  - No reload after destroy.
- **e2e:**
  - `POST /v1/dhcpd/restart` on the e2e stack gives 200 `loaded`, and
    GET `/v1/dhcp-events` then holds a `dhcpd-started` after `restarted_at`.
  - Then a bad hand edit to dhcpd.conf, restart again: 502 with non-empty
    `problems`. Restore the file and restart: 200.
- Gate: `MOORING_DHCPD=1 DOCKER_CONTEXT=default scripts/gate.sh --web`, plus
  `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e/ -run TestAPIRestartEndToEnd`.
  Commit `web, e2e: ranges panel refresh; restart end to end (leg 15b-3)`.
