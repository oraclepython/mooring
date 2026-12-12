# Leg 15e: Watches and lifecycle — notes

Status: plan approved by Dan 2026-12-11 ("plan looks good, proceed"); building.
Design: `docs/design/2026-12-08-dns-lifecycle-design.md` §4.3, §4.4, §4.5,
§5 (incl. §5.1–§5.4), §6.2, §7, §13 #2/#10/#11, §14 #1/#3.
Plan: `docs/plans/leg-15e-watches-lifecycle.md`. Branch
`leg/15e-watches-lifecycle` from main 789ea6f.

## 1. Scope

The last leg of the DNS lifecycle design (§9 item 5):

- **Watches** (event type + target) with CRUD. Every reservation gets a
  `dhcpack` watch automatically: the existing ones once, on the first start
  of 15e; new ones when they are created. Removing that watch makes the
  host **not tracked**.
- **Last seen** per reservation, from `dhcpack` events.
- **Watched-time clock:** time while Mooring is not watching does not count
  toward the thresholds.
- **Stale** at 14 days: Mooring removes the host's A and PTR (via the 15d
  runner) and lists the host for review.
- **Automatic deletion** at 90 days, by an automatic deployment (cause
  `lifecycle`, `who = mooring`). It starts **off** (§14 #1).
- **Lifecycle settings** through the API (§5.1), with a dry run and an
  `effect`. The dynamic grace and dynamic clean-up move from 15d's constant
  into these settings.
- **Generic notification list** (§14 #3, deferred from 15d-15).
- **Web:** a "Lifecycle" page, a lifecycle block on the reservation page,
  and notifications in the header.

Not in 15e: e-mail/SMS notification channels (§14 #3); custom event types
(§4.3, "if ever added"); B-156 (Dan's per-record decisions).

Three parts, built in order on one branch:
- 15e-1 core: store, pure lifecycle rules, recording of last seen, outages,
  and notifications for watch matches.
- 15e-2 behaviour: settings API, watches API with automatic tracking, and
  the engine (stale → DNS, delete → automatic deployment).
- 15e-3 reads, web, e2e.

## 2. Rulings (Claude's calls, plan 2026-12-11)

- 15e-1: **Watch shape.** `{id: "watch=<uuid>", type, target_kind:
  host|ip|mac|subnet|all, target, notify, auto, created}`.
  - `type` is one of the built-in host event types: `dhcpack`,
    `dhcprelease`, `decline`, `abandoned`, `no-free-leases`,
    `ddns-update`, `ddns-failure`.
  - Server events (`dhcpd-*`, `gap`) are refused (422 `server_event`):
    they are always on (§4.3).
  - `type + target_kind + target` is unique (409 `duplicate_watch`).
  - The automatic tracking watch is `dhcpack` on `host`, with
    `notify: false` and `auto: true`.
  - A watch created by hand defaults to `notify: true`.
  - A host is **tracked** while any `dhcpack` watch on that host exists.
- 15e-2: **What a watch does.**
  - `dhcpack` on a host drives tracking (last seen, stale, delete).
  - A watch with `notify: true` adds a notification per matching event.
  - Watches never delete or rewrite anything (§4.3: custom = record and
    notify).
  - Matching by target:
    - host: the event's IP is one of the host's fixed addresses;
    - ip, mac: equality, MAC lower-case with colons;
    - subnet: the IP lies in the subnet; or, for `no-free-leases`, the
      `detail.network` equals the subnet's `<net>/<bits>`;
    - all: every event of the type.
- 15e-3: **Last seen.** A `dhcpack` whose IP is a fixed address of host H
  counts for H when:
  - the MAC equals H's `hardware ethernet`; or
  - H has a client identifier (§13 #11: the client ID identifies the
    device, so any MAC counts).

  Otherwise it is an **IP/MAC mismatch**: a `warning` notification naming
  the IP, the event's MAC and the host. It is report only and never blocks
  anything (§4.3). Last seen is stored per host, independent of event
  retention (§13 #2), and only moves forward.
- 15e-4: **Watched-time clock (§5 safety).** Mooring stores *outages*,
  intervals in which it was not watching:
  - **Gate closed:** opens on every gate change to closed (all reasons:
    deploying, dhcpd down, events unavailable, …) and ends when the gate
    opens.
  - **Mooring down:** at start, an outage runs from the last moment Mooring
    is known to have been watching (the newest `received_at` in
    `dhcp_events`, else the last outage's end) to the start time.
    Overestimating is safe: it only delays stale.
  - **Gap events:** `[detail.start, detail.end]`. A null start is replaced
    by the `received_at` of the event stored before the gap.

  A host's age is `now − since − (outage time within [since, now])`, where
  `since = max(last_seen, tracked_since)`. No timer polls the clock.
- 15e-5: **States** (`lifecycle.State`):
  - `not_tracked`: no `dhcpack` watch on the host.
  - `stale`: `stale_enabled` and age ≥ `stale_after_days`.
  - `never_seen`: tracked, no DHCPACK yet, below the stale threshold.
  - `active`: everything else.

  A never-seen host goes stale like any other: its clock runs from
  `tracked_since` (§5: "existing reservations start their clock on the day
  this ships"). `stale_at` and `delete_at` are wall-clock projections:
  `now + remaining watched time`. They are moved by every outage.

  Delete-eligible: `delete_enabled`, tracked, and age ≥
  `delete_after_days`.
- 15e-6: **Engine timing (no polling).**
  - The engine runs on: start; every stored `dhcpack`; every gate change;
    every settings PATCH; every applied deployment; and one timer set to
    the earliest future `stale_at` / `delete_at`.
  - That timer has a 1 h floor and a 24 h ceiling. The ceiling is a safety
    net, logged at DEBUG.
- 15e-7: **Stale → DNS.**
  - A stale host is left out of the DNS runner's desired set
    (`Runner.Exclude`). Its owned records become leftovers, which the 15d
    planner removes conditionally.
  - On every transition into or out of `stale`, or into or out of
    `not_tracked`, the engine queues a sweep of the zones that hold that
    host's records (`dnsrec.ZonesChanged` on desired with and without the
    host).
  - With DNS writes off, the removals appear as `would_remove` findings
    (15d-1).
  - When a stale host is seen again (ACK), it returns to `active`. dhcpd
    re-adds the records itself (`update-static-leases on`), and the sweep
    verifies them.
- 15e-8: **Automatic deletion** (§5, approach A):
  - **Conditions:** `delete_enabled`, the gate open, no deployment running,
    and the **draft empty**.
  - **What it does:**
    - Removes every delete-eligible host in one draft change (summary
      `lifecycle: delete N reservation(s) not seen for D days`).
    - Then deploys it, with context actor `mooring`, via `lifecycle`, and
      cause `lifecycle`.
  - **History:** entries get `by: automatic`, `actor: mooring` and a
    `reason` per host: `stale: not seen for <D> days (last DHCPACK <time>
    from <mac>)`, or `stale: never seen since tracking began <date>`.
  - **Draft not empty:** it waits. It adds one `lifecycle-delete-waiting`
    notification per day while it waits (§13 #10).
  - **Deploy fails after the change was staged:**
    - the deletion stays in the draft (it is never reset, because Dan's
      edits may be in it);
    - an `error` notification `lifecycle-delete-failed` is added;
    - no retry until the draft is empty again.
  - **Mass-deletion guard:** when the eligible hosts are more than half of
    the tracked hosts and more than 3, nothing is staged. A
    `lifecycle-delete-held` error notification lists them instead (the same
    spirit as 15d's mass-removal guard). Cost if wrong: a big legitimate
    deletion waits for Dan.
- 15e-9: **Tracking new and seeding.**
  - `OnApplied` (deploy, restore, reconcile, lifecycle): every host present
    in After and not in Before gets a lifecycle row with `tracked_since =
    now`, and also an automatic watch when `tracking_new_reservations`.
  - Hosts in Before and not in After lose their watches and lifecycle row;
    the change history keeps them.
  - **Seeding:** on the first start of 15e (settings `seeded = false`),
    every host of the applied model gets a row and an automatic watch, then
    `seeded = true`. A host Dan untracked later is never re-tracked by a
    restart.
- 15e-10: **Settings.**
  - **Storage:** one row, with defaults as in §5.1. The ETag is the row's
    `version` (`"<n>"`). `seeded` is internal, not in the API.
  - **Validation (422 per field, code `invalid_setting`):**
    - `stale_after_days` 1–365;
    - `delete_after_days` greater than `stale_after_days` and ≤ 3650;
    - `dynamic_grace_minutes` 5–1440;
    - `delete_enabled` needs `stale_enabled`;
    - unknown fields → 400 `unknown_field`.
  - **Effect:** the dry run and the PATCH answer carry
    `effect: {stale: [...], delete: [...]}`. Each item is `{id, name, ips,
    last_seen, state}`, listing the hosts **newly** stale or
    delete-eligible under the new values.
  - **On a PATCH:**
    - one history entry: entity `settings=lifecycle`, kind
      `lifecycle-settings`, before/after the whole object, cause
      `lifecycle`, `by: manual`;
    - an `info` notification `lifecycle-settings-changed` carrying the
      effect;
    - SSE `lifecycle`.
- 15e-11: **Dynamic grace and clean-up from the settings.**
  - The runner reads `dynamic_grace_minutes` per job, in place of the
    constant `dnsrec.Grace`. Lease-end jobs are queued at `ended_at + grace`
    read at that moment.
  - With `dynamic_cleanup_enabled = false`, an ended lease's `dyn-` leftover
    is reported as a new finding kind `dynamic_leftover` and not removed.
    Remove on the DNS page accepts it.
  - The dynamic grace stays wall-clock from `ended_at` (15d-6). Watched
    time applies to the reservation clocks only. Cost if wrong: a leftover
    removed during an outage, which dhcpd would have removed anyway.
- 15e-12: **`MOORING_DNS_SWEEP_HOURS` stays an env variable**, like
  `MOORING_DRIFT_SAFETY_POLL_S`. It is a safety-net poll interval, not a
  lifecycle rule. The 15d notes' "sweep hours into the settings" is dropped.
  Dan may overrule.
- 15e-13: **Notifications.**
  - **Shape:** `{id: "notification=<uuid>", time, type, severity:
    info|warning|error, title, entity, detail, read_at}`.
  - **Storage:** stored; pruned with the event retention
    (`MOORING_LEASE_HISTORY_DAYS`, C4).
  - **Live:** SSE `notification` with the row.
  - **Types (closed set):**
    - `watch-match`, `ip-mac-mismatch`;
    - `host-stale`, `host-active-again`;
    - `lifecycle-settings-changed`;
    - `lifecycle-delete-waiting`, `lifecycle-delete-held`,
      `lifecycle-delete-failed`, `lifecycle-deleted`, `lifecycle-stale-held`;
    - `dhcpd-died`, `dhcpd-config-error`, `gap` (server events, always on).
  - **Not in the list:** DNS findings stay on the DNS page (15d-15).
- 15e-14: **History cause `lifecycle`.**
  - `GET /v1/history?cause=` accepts `lifecycle`.
  - Watch create/delete is a history entry: entity the watch id, kind
    `watch`, name `<type> <target_kind> <target>`. `by` is `manual`, or
    `automatic` for automatic watches.
- 15e-16: **Stale brake** (build, Task 6 review): in one engine pass,
  if the hosts newly becoming stale are more than half of the tracked hosts
  and more than 3, none is marked; an `error` notification
  `lifecycle-stale-held` (at most once per day) lists them. Not applied in
  the first pass after a settings change (a deliberate PATCH applies as
  configured, §5.1). Protects DNS against a clock or data bug.
- 15e-15: **Stale hint** (§5.3) is web copy only: "Apple device? Check that
  Private Wi-Fi Address is Fixed or Off for this network."

## 3. Endpoints

- `GET/POST /v1/watches` and `GET/PATCH/DELETE /v1/watches/{id}`.
- `GET/PATCH /v1/settings/lifecycle` (also with `?dry_run=1`).
- `GET /v1/lifecycle`.
- The `lifecycle` field on `GET /v1/reservations/{id}`.
- `GET /v1/notifications`, `POST /v1/notifications/{id}/read` and
  `POST /v1/notifications/read`.

The exact shapes are in the plan's Global constraints.

## 4. Progress

Done 2026-12-11; see §5.

## 5. Results

Built by sonnet subagents with a review per task, a whole-branch review and
one fix wave (all reviews clean at the end). Gate green; e2e
`TestLifecycleEndToEnd` passes with a real DHCPACK.

| Task | What | Commits |
| --- | --- | --- |
| 1 | Store: watches, host lifecycle, outages, lifecycle settings, notifications; migration 0014 | 3c56bf7, c783397 |
| 2 | `internal/lifecycle`: watched-time clock, states, effect; `semantic.Reservations` | 5966727 |
| 3 | Recorder: last seen from DHCPACK, outages (gate, gap, Mooring down), `Notify` | 6a1f6c4 |
| 4 | `GET/PATCH /v1/settings/lifecycle` with dry run and effect; DNS grace and clean-up from settings | e28c39d, 9187828 |
| 5 | Watches CRUD, automatic tracking, one-time seeding, watch history | c86a017 |
| 6 | Engine: stale → DNS records removed via `Runner.Exclude`; stale brake (15e-16) | 3d235ed, e9717b2, 2ace03a |
| 7 | Automatic deletion (off by default), cause `lifecycle`, staged-change retry | 27e9f7e, 5d5c672 |
| 8 | `GET /v1/lifecycle`, notifications API, reservation `lifecycle` field | 963f228 |
| 9 | Web: Lifecycle page, reservation block, bell and notifications page | 77fe92b |
| 10 | e2e and README §11 "Upgrade to leg 15e" | ebef1b7 |
| Fix wave | Outage evidence read before the start-time prune; outages kept while they affect a host; engine held after a watch-record store error (`lifecycle-held`); reservation GET degrades to `lifecycle: null`; seeding after import / first apply, continues per host; stale/active history entries; full SSE notification row; `dry_run` 1/0 in OpenAPI; confirm before enabling deletion with hosts due | 69bcea2 |

Skipped (to backlog B-159..B-161): engine start race (fail-safe), effect
clock seam, shutdown notification noise, and the per-task minors.

### Deployed on ns10 (2026-12-12)

On Dan's go, README §11 "Upgrade to leg 15e": images f9aee6b built and
delivered (IDs matched), data backed up to
`/dockerdata/mooring/data.bak-f61f08f`, old `compose.yml` and `.env` kept as
`*.f61f08f` (compose.yml unchanged), `MOORING_VERSION=f9aee6b`, started
2026-12-12 00:15Z; all three services healthy, no ERROR log lines.

After the start: 39 reservations tracked (38 `never_seen`, 1 `active`);
settings stale 14 d, delete 90 d, `delete_enabled` false; no notifications;
drift false, last deployment unchanged (2026-12-11 18:32Z); DNS writes on,
4 zones, 14 findings (mostly B-156 leftovers). Turning deletion on needs
Dan's go.

## 6. Notes for later legs

- Deploy is a separate go: §11 "Upgrade to leg 15e" (migration 0014; take
  the data backup). After the first start every reservation is tracked and
  `never_seen`; `delete_enabled` stays off until Dan turns it on.
- `lifecycle-held` means the outage record failed; the engine marks nothing
  stale and deletes nothing until Mooring restarts cleanly.
- Outages are pruned only past min(retention, oldest host since), so the
  table can grow while a long-tracked host is unseen (B-160).
- The staged deletion retry lives in memory and is lost on restart (the
  draft keeps the change; Dan sees it).

## 7. Decision log

1. Plan, 2026-12-11, Claude: rulings 15e-1..15 above.
2. Plan approval, 2026-12-11, Dan: "plan looks good, proceed".
3. Build, 2026-12-11, Claude: stale brake 15e-16 (Task 6 review); prune in the start-time `pruneAll`; unknown PATCH fields → 400 `invalid_body`; `dry_run` accepts true/false/1/0; `Reason` prints delete days.
4. Final review, 2026-12-11, Claude: fix wave I1–I4 + M1–M6. Outage evidence is read before the prune; outages are kept while they can affect a host's age; a failed outage write holds the engine (`lifecycle-held`) until restart; seeding runs after import and first apply; stale/active transitions write history (cause `lifecycle`, by automatic). M7–M9 deferred.
5. Merge, 2026-12-11, Dan: "merge" (held by Claude until the fix wave and its re-review were clean). No deploy go.
6. Deploy, 2026-12-12, Dan: "deploy and upgrade to 15e on ns10" — deployed f9aee6b (see §5); deletion stays off.
