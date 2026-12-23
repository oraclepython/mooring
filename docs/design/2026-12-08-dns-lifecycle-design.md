# DNS lifecycle, event generator and change history: design

Status: design agreed with Dan in conversation on 2026-12-08; this document
records it. Awaiting Dan's review of the written text. Builder check (a sonnet
reviewer reading it as the builder) **not yet run**: run it before planning.
Branch `design/dns-lifecycle` from main bf0160c.

## 1. Why

ns10's DNS zones (held by Technitium on ns10, `dns-server` container, updated
by dhcpd with RFC 2136 + TSIG key `rndc-key`) drift away from reality and
nobody notices:

- Clients that ask to update their own A record (Windows by default) get only
  a PTR from dhcpd (`allow client-updates`); their own unsigned update is
  refused, so the A record never exists. dhcpd logs nothing: a silent failure.
- With `update-static-leases on`, reservations get records but dhcpd never
  removes them (fixed-address hosts have no lease to expire). Deleting,
  renaming or renumbering a reservation leaves the old A and PTR behind
  (e.g. the renames and renumbering of 2026-12-06).
- Mooring sees dhcpd's config and its DDNS failure lines on request, but never
  looks at DNS itself.

Dan's goal: DNS for the DHCP zones is kept correct continuously, not cleaned
once. This is Dan's silent-failure rule applied to DNS: anything that goes
wrong is fixed or reported.

## 2. Rules (Dan, 2026-12-08)

- **D1. Every address in use has both records.** A device that receives an IP
  has an A record (name → IP) and a matching PTR (IP → name).
- **D2. Records go when the address goes.** Deleting a reservation removes its
  A and PTR at once; a stale reservation loses them (§5).
- **D3. dhcpd always writes both A and PTR, named from `ddns-hostname`, never
  from what the client reports.** (`deny client-updates`, §8.)
- **D4. Same device, new MAC or client ID** (the reservation, identified by its
  synthetic id, is "the device"): A and PTR are updated at once for the same
  `ddns-hostname`, with the new or existing IP.
- **D5. IP change (or rename): no leftovers.** Nothing in the forward or
  reverse zones still points at the old values.
- **D6. Active reservations are the source of truth and are repaired
  automatically**, including the common cases: an A record pointing at a
  different IP, a PTR pointing at a different name. (Dan: "most of the cases";
  repaired automatically for active reservations.)
- **D7. Dynamic devices get IP-based names** (`dyn-192-168-40-77`), so a
  dynamic device can never take a reserved name (§8). Dan: "looks good".

Claude's proposals recorded as part of the design (Dan did not object):
- Dynamic leases (Dan, 2026-12-08: far shorter, stricter thresholds than
  reservations): while a lease is active dhcpd owns its records and Mooring
  only checks them (mismatch reported); once the lease has ended, leftovers
  are removed by Mooring after a short grace period (§5.4).
- A dynamic device claiming a reserved name: the reservation wins; Mooring
  restores the reservation's records and reports the MAC. (D7 makes this
  rare.)
- Records in the four DHCP zones that Mooring cannot attribute to any
  reservation or lease: **reported, not removed** (may be hand-entered), at
  least at first.
- Mooring only manages names inside the zones dhcpd updates (today four:
  two forward `wired.…`, `wifi.…`, two reverse `30.168.192.in-addr.arpa.`,
  `40.168.192.in-addr.arpa.`). Other Technitium records are never touched.

## 3. Goals, non-goals, anti-goals

Goals: §2 rules hold continuously; every automatic change is searchable in
the change history; dhcpd failures to load are seen as events, not guessed.

Non-goals: tying Mooring to Technitium (no Technitium HTTP API "yet", Dan);
editing Technitium's configuration; DHCPv6; DNS outside the DHCP zones.

Anti-goals (a failure even if it works):
- Mooring deleting a live device's reservation or records because Mooring
  itself was not watching (outage, lost log, watcher restart).
- Mooring and dhcpd overwriting each other's DNS writes (flip-flopping).
- Automatic changes that cannot be found afterwards.
- Polling as the primary mechanism (Dan's no-polling rule: events first, a
  poll only as a configurable safety net).

## 4. Event generator (Dan's architecture)

Mooring gets an event publisher–consumer architecture.

### 4.1 Publisher: `mooring-helper publish-events`

- A separate process in the helper container (approach 1, Dan: "inside the
  helper, as a separate process"). Same binary, own mode.
- Follows dhcpd's log (Docker container log stream of `MOORING_TARGET`,
  `follow=true`) **and** Docker's event stream (container start/die/restart
  with exit codes). The helper already reads that log (`ddns-log`, via
  `internal/helperproto/docker.go:174`) and already knows the
  `Server starting service.` marker (`cmd/mooring-helper/main.go:105`).
- Keeps a **cursor** (timestamp of the last line read, persisted). On
  reconnect it resumes from the cursor; if it cannot (log rotated, container
  recreated, cursor older than what Docker still has), it publishes an
  explicit **gap** event (start, end). A restart of the `publish-events` process is
  itself a gap.
- Matches each line against the event types (§4.3) and active watches (§4.4);
  publishes matches to the API over the helper's existing socket path
  (builder decides the exact channel; it must survive an API restart:
  undelivered events are buffered and re-sent; the consumer is idempotent,
  events carry a stable id = source timestamp + line hash).
- Never takes the deployment lock.

### 4.2 Helper modes (Dan: every mode has its own argument)

| Command | Does |
|---|---|
| `mooring-helper serve` | today's default behaviour: deployment socket (deploy, validate, `ddns-log`), status socket, deployment lock |
| `mooring-helper publish-events` | log + Docker event follower and publisher (§4.1) |
| `mooring-helper run` | container entry point: starts `serve` and `publish-events` as child processes, restarts a failed child with back-off, forwards signals and stops both cleanly, health covers both (a dead `publish-events` = unhealthy helper, not silent) |
| `mooring-helper version` | unchanged |

No argument: print usage, exit 2. Nothing runs by default. Dockerfile CMD and
`deploy/compose.yml` call `run` explicitly (upgrade step in deploy/README §11).
Watching and publishing stay one mode (`publish-events`): splitting them adds a
hand-over between processes with no isolation gain. Name (Dan): `publish-events`, because this mode only produces/publishes
events; consumers are elsewhere.

### 4.3 Event types

Built in, written in code, each tested against real log lines of the pinned
dhcpd image (`wastrachan/dhcpd@sha256:12f36271…`):

Host events (carry IP and, where the line has it, MAC; always correlated to a
host or IP, Dan):
- `dhcpack`: `DHCPACK on <ip> to <mac> …`
- `ddns-failure`: DDNS update failure lines (the patterns `ddns-log` already
  uses)
- `ddns-update`: dhcpd's own successful DNS update lines (used to verify
  what dhcpd wrote, §6.4)
- `dhcprelease`: `DHCPRELEASE of <ip> from <mac>` (starts the dynamic-lease
  grace period, §5.4)
- `decline` (DHCPDECLINE, address conflict), `abandoned`, `no-free-leases`
  (pool exhausted: correlated to subnet/pool) and similar: record + notify.

Server events (no host; **always on, cannot be removed**; Claude's proposal,
taken as agreed):
- `dhcpd-started`: `Server starting service.` after a container start.
- `dhcpd-config-error`: `Configuration file errors encountered` + exit.
- `dhcpd-died`: Docker `die` (exit code).
- `gap`: the publisher could not see the log for an interval.

Custom (user-defined) event types, if ever added: **record and notify only**.
Anything that deletes or rewrites DNS or config comes only from built-in types
whose behaviour is in code (Dan agreed).

Matching a host event to a host: IP first (a reservation's fixed address,
else a lease), then MAC checked. IP and MAC disagreeing is its own reported
event (another device using a reserved address). It is **report only**: it
never blocks or delays dhcpd's DNS writes or Mooring's own (Dan, 2026-12-08,
after checking the iPhone private-address case, §5.3).

### 4.4 Watches (Dan's CRUD)

- A watch = event type + target. Target: a host (by synthetic id), an IP, a
  MAC, a subnet, or all. Synthetic id per watch (Dan's key rule: names never
  in URIs).
- `GET/POST /v1/watches`, `GET/PATCH/DELETE /v1/watches/{id}`.
- **Every reservation gets a `dhcpack` watch automatically** (on create; all
  existing reservations on the day this ships). Dan: this is what drives the
  cleanup of the DNS zones.
- Removing a host's `dhcpack` watch = the host is **not tracked**: no clock,
  never stale, never auto-deleted. Shown as "not tracked" (per-host opt-out).
  Removing a watch never causes a deletion.
- Server events are not watches (§4.3).

### 4.5 Consumer (the API)

- Stores every event (table with retention, like lease history; retention
  configurable) and fans it out on the existing SSE stream
  (`internal/events` hub) to the web UI.
- Routes by type: `dhcpack` → last-seen + D1 check for that host;
  `ddns-failure` → report + repair per §6; `dhcpd-*` → the gate (§4.6) and
  deployment results; `gap` → clocks (§5); others → record + notify.

### 4.6 The dhcpd-ready gate (Dan: a gate, not a trigger)

- One state: **dhcpd ready**, open or closed.
- Opens on `dhcpd-started` once dhcpd runs the applied config. Closes when a
  deployment starts, on a restart, `dhcpd-died`, `dhcpd-config-error`.
- Triggers of DNS work are separate (§6.2). Work produced while the gate is
  closed waits in a **persistent queue** (store table: survives a Mooring
  restart) and runs when the gate opens. Opening the gate only releases queued
  work; it starts nothing on its own. If dhcpd stays down, nothing is written
  and Dan is told.
- This replaces the timestamp heuristic of `GET /v1/drift`'s `dhcpd` block
  (ctime vs StartedAt + 10 s grace) and so solves **B-123** (false `stale`);
  **B-124** (restart button) reports "restarted and loaded" or "refused the
  config: <line>" from the same events; **B-051** (DDNS feedback pull-only)
  becomes push.

## 5. Reservation lifecycle

- **Last seen** per reservation = time of the last `dhcpack` for it. Needed
  because dhcpd writes no lease for fixed-address hosts, so the leases view
  cannot show reserved-device activity.
- **Stale after 14 days** without a DHCPACK (Dan: "match whatever Windows DNS
  is doing": Windows scavenging default 7 days no-refresh + 7 days refresh).
  Stale: Mooring removes its A and PTR, lists the reservation as stale in the
  UI for review. The reservation stays. Device returns → dhcpd re-adds the
  records on the first ACK (`update-static-leases on`,
  `update-optimization off`), Mooring verifies, clock resets.
- **Auto-delete after 90 days** without a DHCPACK (Dan: "3 months"; Claude
  read it as a fixed 90 days). UI shows "deleted in N days" from day 14.
- Both thresholds, and tracking itself, are **settings managed through the
  API and the web UI** (§5.1, §5.2; Dan, 2026-12-08), not env variables.
- **Delete reaches ns10 by approach (A)** (Dan): Mooring deploys by itself, an
  automatic deployment containing only the deletions, with its own cause
  (e.g. `lifecycle`) and `who = mooring`. If a draft is open (deployments need
  an empty draft), it waits until Dan's draft is deployed or reset. Its DNS
  records are already gone (day 14).
- **Manual delete** of a reservation: A and PTR removed at once (§6).
- A reserved device that seems to have disappeared may have a **rotating
  private MAC** (§5.3).
- Safety (Claude's rules, part of the design):
  - The clock only counts time while Mooring is watching: `gap` intervals,
    `publish-events` down, Mooring down, dhcpd down do not count toward 14 or 90.
  - Existing reservations start their clock on the day this ships; a new
    reservation starts at creation.
  - Untracked hosts (no `dhcpack` watch) never go stale.

### 5.1 Lifecycle settings (API; Dan: configurable via API calls)

One settings object, stored in the store (not env), versioned with an ETag
like the draft. Every change is a change-history entry (§7: who, before,
after).

| Setting | Default | Meaning | Validation |
|---|---|---|---|
| `tracking_new_reservations` | `true` | a new reservation gets a `dhcpack` watch automatically (last seen) | bool |
| `stale_enabled` | `true` | stale handling on (records removed at the threshold) | bool |
| `stale_after_days` | `14` | days without a DHCPACK before stale (Windows scavenging default 7 + 7) | integer 1–365 |
| `delete_enabled` | `false` | automatic deletion on | bool; needs `stale_enabled` |
| `delete_after_days` | `90` | days without a DHCPACK before automatic deletion (Dan: 3 months) | integer, > `stale_after_days`, ≤ 3650 |
| `dynamic_cleanup_enabled` | `true` | remove a dynamic lease's leftover A/PTR after the lease ended (§5.4) | bool |
| `dynamic_grace_minutes` | `60` | minutes after a dynamic lease ended (expiry or release) before leftovers are removed | integer 5–1440 |

API (singleton resource, no name in the path):
- `GET /v1/settings/lifecycle` → the object + ETag.
- `PATCH /v1/settings/lifecycle` (`If-Match`) → 200 with the new object;
  422 per field on validation errors (e.g. `delete_after_days` not greater
  than `stale_after_days`).
- `PATCH …?dry_run=1` → no change; returns the **effect**: which reservations
  would become stale now and which would be deleted now under the new values
  (ids + names + last seen). Same idea as the batch dry run.
- Lowering a threshold applies **as configured** (Dan, 2026-12-08: no grace
  period): hosts the new values make stale or delete-eligible are handled at
  once by the normal lifecycle (stale: records removed; delete: the automatic
  deployment, §5). Instead, Mooring **displays a notification**:
  - the PATCH answer carries `effect` (as the dry run: ids, names, last seen
    of the reservations made stale and made delete-eligible by this change);
  - a `lifecycle-settings-changed` event (SSE + stored) with that list, shown
    as a notification in the web UI to every open session, and kept in the
    change history with the settings before/after;
  - the settings form shows the dry-run preview before Save, so the effect is
    visible before it happens.
- Per reservation: `GET /v1/reservations/{id}` gains read-only `lifecycle`:
  `{tracked, last_seen, state: active|stale|not_tracked|never_seen,
  stale_at, delete_at}`. Tracking a single host on/off is its `dhcpack`
  watch (§4.4): `POST/DELETE /v1/watches`, offered as a button.
- `GET /v1/lifecycle` → the list for the UI: every reservation with the
  fields above, filterable by `state`, sortable by `last_seen` / `delete_at`.

### 5.2 Web UI: new "Lifecycle" section (Dan)

A new entry in the main navigation, "Lifecycle", with two parts:

```
Lifecycle
┌ Settings ───────────────────────────────────────────────────────────┐
│ [x] Track new reservations (last seen)                              │
│ [x] Mark stale after [ 14 ] days without DHCPACK  (DNS removed)     │
│ [x] Delete after     [ 90 ] days without DHCPACK                    │
│ [x] Remove dynamic leftovers [ 60 ] minutes after the lease ended   │
│ Preview: 2 become stale now, 1 eligible for deletion  [Save]        │
└─────────────────────────────────────────────────────────────────────┘
Reservations   [All ▾ Active | Stale | Not tracked | Never seen]  search[  ]
 Name          IP             Last seen          State     Deleted in  
 dcdell        192.168.30.10  2026-12-08 14:02   active    —          [Untrack]
 xboxs         192.168.40.5   2026-11-20 09:11   stale     72 days    [Untrack]
 oldprinter    192.168.30.15  never (since ship) never_seen —         [Track]
```

- Settings form: changing a value runs the dry run first and shows the
  preview; Save is the PATCH. Validation errors shown per field.
- The table updates live from the SSE stream (a DHCPACK moves a host back to
  active without reload).
- Each row links to the reservation; the reservation page shows the same
  lifecycle block (last seen, state, dates, Track/Untrack) and its History
  tab (§7).
- Stale rows are the "review" list Dan asked for. Each stale row carries a
  hint: "Apple device? Check that Private Wi-Fi Address is Fixed or Off for
  this network." (§5.3)

### 5.4 Dynamic leases (Dan, 2026-12-08)

Dynamic leases get far shorter and stricter thresholds than reservations.
They have a natural end (the lease; ns10 lease time 24 h), so no last-seen
clock, no 14/90 days and no deletion step (there is no reservation).

- dhcpd keeps lease state and normally removes a dynamic lease's A and PTR on
  expiry or release. It fails silently when the removal fails (no retry),
  when dhcpd is down at lease end, or for abandoned addresses.
- **While the lease is active:** dhcpd owns its records; Mooring checks them
  and reports a mismatch.
- **When the lease ends:** expiry (the lease's end time, from the lease file
  Mooring already watches via `mooring-leases`) or release (`dhcprelease`
  event) starts a grace timer, default **60 minutes**
  (`dynamic_grace_minutes`, §5.1).
- **After the grace period:** any A or PTR still pointing at that address or
  its `dyn-…` name is a leftover; Mooring removes it with a conditional write
  (only if it still points there) and records it in the change history with
  the reason. The grace period lets dhcpd's own removal go first, so the two
  do not collide. A new lease for the same address or name before the timer
  ends cancels it.
- `dyn-…` records (D7) without an active lease behind them are leftovers by
  definition; the full sweep (§6.2) finds them too.
- Same safety rule as §5: time while Mooring is not watching does not count.
- Lifecycle UI (§5.2): the settings form gains "Remove dynamic leftovers
  [x] after [ 60 ] minutes"; the event list shows each removal.

### 5.3 Rotating private MAC addresses (Dan, 2026-12-08)

Reservations on ns10 match by MAC (`hardware ethernet`). Apple devices have
three settings per network: **Off** (hardware MAC), **Fixed** (a private MAC
that never rotates) and **Rotating** (changes about every two weeks). Default:
Fixed on WPA2/WPA3 networks, Rotating on open or weak ones. With a private
address the device sends a generic DHCP hostname, and its client identifier
is believed (unverified) to follow the current MAC. So with Rotating the
device sends nothing stable: dhcpd stops recognising it, it gets a dynamic
lease and a `dyn-…` name, its reservation sees no DHCPACK, goes stale at day
14 and is deleted at day 90. No DHCP server can follow it; the fix is on the
device (Fixed or Off). B4 does not fire in this case (the new IP is not a
reserved one). Mooring's part: the hint on stale rows (§5.2). Sources: Apple
Support 102509 and HT211949.

## 6. DNS reconciliation

### 6.1 Channel (Dan)

- Mooring sends RFC 2136 updates and reads zones by zone transfer (AXFR),
  signed with `rndc-key`: the same channel and key dhcpd uses. Key already in
  Mooring's store; never printed. No Technitium API (not "yet").
- Go library: `github.com/miekg/dns` (TSIG, AXFR, update prerequisites).
  Claude's call.
- Dan believes Technitium allows zone transfers for that key. A read-only AXFR
  probe of the four zones with the key runs early, but **does not hold up
  development** (Dan): if refused, Dan changes the Technitium setting while
  building continues.
- DNS work lives in the API (it has the store, the key, the history).

### 6.2 Desired state and triggers

For every active (tracked, not stale) reservation: A
`<ddns-hostname>.<subnet's ddns-domainname>` → fixed address, and only that;
PTR `<fixed address reversed>` → that name, and only that. The zone comes from
the subnet's `ddns-domainname` (wired and wifi names in their own zones).
Desired state is computed from the **applied** config, never the draft.

Triggers (each produces DNS work, run when the gate is open):
- a deployment applied: the reservations it changed, using before/after from
  the change history (D4, D5: remove the old A and old PTR, write the new);
- a `dhcpack` event: that host (D1);
- a reservation going stale (remove) or deleted (remove);
- full sweep of each zone against desired state: at Mooring start, after each
  deployment, and once a day as a configurable safety net (no-polling rule).

### 6.3 What a check does with a difference

| Case | Action |
|---|---|
| Active reservation: A or PTR missing | write it |
| Active reservation: A points at another IP, PTR at another name (D6) | overwrite |
| Old name / old address left by rename, renumbering, delete, stale | remove |
| Dynamic lease active: record mismatch | report only (dhcpd owns it) |
| Dynamic lease ended, grace period over: record left | remove (§5.4) |
| Dynamic device holds a reserved name | restore reservation's records, report the MAC |
| Record in the DHCP zones attributable to nothing | report only |

Every write or removal goes into the change history (§7) with the record
before and after and the reason, and Dan is notified (UI/SSE).

### 6.4 Cooperation with dhcpd (dhcpd does not know Mooring exists)

- **Same values:** Mooring writes only what dhcpd itself would write for a
  reservation (D3: name from `ddns-hostname`, fixed address from the applied
  config). Later dhcpd writes are identical; repeated writes change nothing.
- **Order:** Mooring writes only through the gate (§4.6), so dhcpd never runs
  an older config after Mooring wrote.
- **Split of duties:** dhcpd writes when devices get addresses and never
  deletes reservation records (no lease); Mooring writes on config change and
  is the **only deleter** of reservation records.
- **Conditional writes:** every Mooring update carries an RFC 2136
  prerequisite (e.g. delete PTR X → N only if it still says N). If refused,
  Mooring re-reads and decides again instead of overwriting.
- **Verification:** `ddns-update` and `ddns-failure` events show what dhcpd
  wrote; Mooring checks it against desired state.
- The one real collision (dynamic device reporting a reserved name, overwrite
  with conflict detection off, then removal at lease expiry) is closed by D7.
  Rejected alternatives: turning conflict detection on (Mooring would have to
  compute dhcpd's DHCID records: complex, fragile); detect-and-repair only
  (window where the name points at the wrong device).

## 7. Change history (Dan: covers all changes)

- Every applied change, manual or automatic, gets an entry: when; which
  deployment; who (token/session, or `mooring` for automatic actions); the
  entity id plus its name, IP, MAC at that moment (kept after deletion);
  action (created / changed / deleted); field values before and after
  (secrets masked); reason for automatic actions (e.g. `stale: not seen for
  90 days (last DHCPACK 2026-09-09 14:02 from 02:…)`).
- DNS actions are entries too ("A `dcdell.wired…` and PTR `11.30.168.192…`
  removed, stale since day 14").
- Search: `GET /v1/history?q=<text>` (name, IP, MAC), `?entity=host=…`,
  `?by=automatic|manual` (optional; **default: all**, Dan), cause, date range.
  Resource paths stay id-based.
- Web: a History page with a search box; a History tab per reservation.
- A deleted reservation's last state is kept, so the history can **restore
  it** as a new draft change.
- Today a deployment carries only id, status, times, hash, backup, and a
  revision with `cause` + `summary`; draft changes are stored without values.
  The history needs before/after values per entity: the builder decides how
  (diff of the parent and new revision models at apply time is the obvious
  source, `equiv`-based).

## 8. Config changes on ns10 (deployed by Dan through Mooring)

1. `allow client-updates;` → **`deny client-updates;`** (global). Per
   `dhcpd.conf(5)`: allow = client may do its own A (dhcpd writes only PTR);
   ignore = dhcpd writes both but tells the client it may also update; deny =
   dhcpd writes both and tells the client it may not. Deny gives one writer.
   Independent of the rest: can go first.
2. Each dynamic pool: `ddns-hostname = concat("dyn-", binary-to-ascii(10, 8,
   "-", leased-address));` (D7).
3. Every reservation has `ddns-hostname`: Mooring fills it with the
   reservation's name when empty and refuses a reservation without one (new
   check; web form defaults it).
Unchanged and relied on: `ddns-update-style standard`,
`update-conflict-detection off`, `update-optimization off`,
`update-static-leases on`, `use-host-decl-names on`.

## 9. Leg order (replaces the planned leg 15; Dan confirmed 2026-12-08)

The planned leg 15 (B-116, B-121, B-124, B-123, B-125) folds in: B-123 and
B-124 are built on the event generator; B-116, B-121, B-125 stay small items
that can ride along.

1. **15a Config prep:** `deny client-updates`, `dyn-` names, required
   `ddns-hostname` (check + default + web). Dan deploys the config.
2. **15b Event generator:** helper modes (`serve`, `publish-events`, `run`), log +
   Docker follower, cursor + gap, server events, event store + SSE, the gate;
   B-123 replaced, B-124 restart button, B-051 push.
3. **15c Change history:** entries for every change, search API, web page,
   restore-as-draft.
4. **15d DNS reconciliation:** AXFR probe first, miekg/dns client,
   desired state, triggers, conditional writes, repair table, history entries.
5. **15e Watches and lifecycle:** watches CRUD + auto `dhcpack` watch,
   last-seen, stale (14) / delete (90), automatic deployment (A), lifecycle
   settings API (§5.1) and the web "Lifecycle" section (§5.2).

Each leg: notes + plan in `docs/design/leg-15x-*.md`, `docs/plans/…`, Dan's
plan approval, sonnet subagents, gate green, Dan's go for merge and every ns10
step.

## 10. Approaches considered (event generator placement)

1. **In the helper, as a separate supervised process (chosen, Dan).** Helper
   already has Docker access, a socket to the API and log reading; no new
   privileges; process isolation from deployments.
2. New `mooring-events` container: cleanest separation, but a second
   container holding the Docker socket, plus another image, token, service.
3. In `mooring-leases`: rejected, it has no Docker access today.

## 11. Left to the builder

Event wire format and channel helper → API; cursor persistence location;
table schemas (events, watches, last-seen, DNS work queue, history);
retention defaults; exact log regexes (tested against the pinned image);
back-off values in `run`; web layout of History, stale list, events view;
how notifications appear in the UI; OpenAPI shapes and error codes.

## 12. Settled with Dan (2026-12-08)

- C1: the AXFR probe does not hold up development (§6.1).
- C2: leg order 15a–15e confirmed; replaces the planned leg 15 (§9).
- C3: the mode is `publish-events` (it only produces events).
- C4: event retention = the lease-history retention (or the same threshold
  as the other histories; one setting).
- C5: builder check dispatched 2026-12-08.

## 13. Builder check (2026-12-08): Claude's calls

From the sonnet builder check (`.superpowers/sdd/dns-lifecycle/builder-check.md`,
14 questions). Settled here as Claude's calls; Dan's three (#1, #4, #8) are in §14.

- #2 Last seen is stored per reservation, independent of event retention.
  The publisher buffers and re-sends; only events it could not deliver or
  never saw make a gap. A Mooring outage with full replay is not a gap.
- #3 Fallback if Technitium refuses AXFR or update prerequisites: per-name
  DNS queries (A, PTR) instead of zone transfers, and unconditional writes
  followed by an immediate re-query; reported as degraded mode.
- #5 Gate at start: open if the dhcpd container is running, started after
  the applied deployment was installed, and the helper's check of the live
  file equals the applied revision; otherwise closed until `dhcpd-started`.
- #6 `ddns-hostname` defaults to the reservation name and follows a rename
  when it equalled the old name; a deliberately different value stays.
  (Changed 2026-12-23, issue #198: a rename never changes it.)
- #7 Helper → API channel (direction, auth): builder's choice, internal
  socket, no new external port.
- #9 Reservations with no fixed address, several addresses, or in a subnet
  without `ddns-domainname` / DDNS off: not tracked for DNS, reported once.
  Several addresses: A + PTR per address.
- #10 An automatic deployment waiting on an open draft: daily reminder
  notification, no other limit.
- #11 (Dan) Client-id hosts: the client ID identifies the device and
  overrides a changed MAC. The device keeps its `ddns-hostname`, IP and
  A/PTR records; its DHCPACKs count for last seen. A MAC change is neither
  an error nor a mismatch report for these hosts.
- #12 Restore-as-draft runs normal validation; conflicts appear as
  validation errors. Before/after kept for every entity kind.
- #13 Lease end times come from the lease-history tables (leg 9b), so the
  60-minute grace survives restarts.
- #14 One retention setting: events = lease history. (Dan) The change
  history is pruned at **6 months** (180 days); restore-from-history works
  within that window.

## 14. Settled with Dan (builder check, 2026-12-08)

1. Enabling automatic deletion (`delete_enabled`) is Dan's standing go for
   Mooring's automatic deletion deployments. It **starts off** for now.
2. Existing leftovers: a **Remove** action (button + API) on each reported
   record, recorded in the change history; no one-off cleanup.
3. Notifications: a stored list shown at the next UI open. E-mail, SMS or
   other channels are not a development priority now.
