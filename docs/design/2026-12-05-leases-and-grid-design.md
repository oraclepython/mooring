# Leg 9b: leases mirror and the free-address grid

Status: **design, for Dan's approval** (2026-12-05; builder check done, its questions settled). Decisions are Dan's unless marked "Claude's call".
Builds on: [`2026-11-19-mooring-design.md`](2026-11-19-mooring-design.md) (§6 storage, §9.2 helper, §9.3 containers), [`2026-12-04-entity-ids-design.md`](2026-12-04-entity-ids-design.md) (synthetic ids), [`2026-12-03-frontend-design.md`](2026-12-03-frontend-design.md) (web), leg 9a (ns10 profile ranges).

## 1. Intent

Mooring today knows what `dhcpd.conf` *declares*. It does not know which devices actually hold addresses. 9b makes dhcpd's live lease state part of Mooring:

- a **leases table** that mirrors `dhcpd.leases` now and becomes Mooring's own source of truth when Mooring later grows into a DHCP server (Dan);
- a **history table** of bindings that ended, kept for a configurable time;
- a **free-address grid** per subnet that shows, for every address, what the config declares and what is live, and lets a reservation start from a free cell.

Why now: placing a new reservation means knowing which addresses are free and which are in use by devices; the config alone cannot say, and clashes (a device leasing a reserved address, dhcpd abandoning an address after a conflict) stay silent today — against Dan's silent-failure rule.

## 2. Goals, non-goals, anti-goals

Goals
- Parse **everything** `dhcpd.leases` can hold (ISC DHCP 4.4; §4); skip nothing silently.
- Store IPv4 leases; report what is not stored as findings.
- Keep the table in step with the file within seconds while dhcpd runs; never let it go stale silently.
- Grid per subnet with lease states, clashes and a "new reservation here" action.

Non-goals
- **Reservation pairs** (`<host>` + `<host>ads` twins, `POST /v1/profile/reservation-pairs`): dropped by Dan 2026-12-05. Per-device filtering moves to a separate mechanism of Dan's in AdGuard Home.
- Retiring the pair-era ns10 checks (`ns10-pair`, `ns10-twin-alone`, `ns10-dns`): Dan wants it, but as a separate item outside this leg (backlog).
- Writing `dhcpd.leases`, ever (design §1 non-goal stands).
- DHCPv6 leases (ns10 runs DHCPv4 only): parsed and reported, not stored.
- Serving DHCP (a later direction; this leg only prepares the table for it).

Anti-goals (failure even if it works)
- A mirror that is stale without saying so.
- A leases watcher that can damage `dhcpd.conf` or `dhcpd.leases`.
- A second process writing Mooring's database.

## 3. Constraints

- Every entity has a synthetic primary key; names never in URIs (Dan's master rule). Leases get ids `lease=<uuidv7>`.
- SQLite (WAL) in the API's data volume; the API is its **only** writer (Dan, this design).
- Every component is a container; nothing installed on the host (design §9.2).
- `dhcpd.leases` sits beside `dhcpd.conf` in the config folder (ns10: `/dockerdata/data/isc-dhcp/config`, 61 lease entries on 2026-12-05).
- Dan's silent-failure rule: Mooring prevents, or detects and reports, what dhcpd fails at silently.

## 4. Parsing `dhcpd.leases`

Sources: the ISC DHCP 4.4 `dhcpd.leases(5)` manual (kb.isc.org, ISC DHCP is end-of-life, 4.4 is the last line) **and** dhcpd 4.4's own parser (`server/confpars.c` `parse_lease_declaration`, `parse_failover_state_declaration`, `parse_ia_*`; `server/db.c` `write_lease` for what is written). The manual ends its list with "other options or statements may appear"; the parser is the complete list, and the catalogue cites it as for `dhcpd.conf`.

Built on Mooring's existing lexer (same token rules). Each declaration is an object; **each statement inside it is its own object**, the way a reservation's options and statements are (Dan).

Top level — all parsed:

| Declaration | Stored? |
| --- | --- |
| `lease <ipv4> { … }` | **yes** (§5) |
| `authoring-byte-order big-endian\|little-endian;` | recorded on the sync |
| `server-duid …;` | finding (informational) |
| `failover peer "<name>" state { my state … at …; peer state … at …; }` | finding |
| `host`, `group`, `subgroup` (OMAPI-created, including `deleted;` rubouts) | finding (they change dhcpd's behaviour outside `dhcpd.conf`) |
| `ia_na`, `ia_ta`, `ia_pd` (DHCPv6) | finding |
| anything the parser does not know | finding `L-unknown` with line, never dropped |

Inside a `lease` — every statement an object:

| Statement | Object |
| --- | --- |
| `starts`, `ends`, `tstp`, `tsfp`, `atsfp`, `cltt` | time: default form `<weekday> YYYY/MM/DD HH:MM:SS` (UTC), `epoch <seconds>;` form, or `never` |
| `binding state`, `next binding state`, `rewind binding state` | state: `free`, `active`, `expired`, `released`, `abandoned`, `reset`, `backup`, `reserved`, `bootp` |
| `hardware <type> <mac>;` | hardware |
| `uid <hex-or-string>;` | client id (colon hex or quoted string with octal escapes, per `lease-id-format`) |
| `client-hostname "<name>";` | client host name |
| `abandoned;`, `bootp;`, `reserved;` | flags |
| `set <var> = <value>;` (incl. `ddns-fwd-name`, `ddns-rev-name`, `ddns-txt`, `ddns-dhcid`, `ddns-client-fqdn`, `vendor-class-identifier`) | variable |
| `option <space>.<name> <value>;` (e.g. `agent.circuit-id`, `agent.remote-id`) | option, typed through the option catalogue |
| `on release \| expiry \| commit { … }` | event, its statements parsed with the `dhcpd.conf` statement model |

The file is a **journal**: dhcpd appends a lease each time it changes; for one address the **last** entry wins; dhcpd periodically rewrites the file compacted (new file, old one renamed `dhcpd.leases~`). A cut-off last entry (read during an append) is not an error: retry once after a short wait, then report.

## 5. Tables

**Identity: per binding** (Dan). A binding is one address held by one client. Client key: the `uid` when present, else the `hardware` address (the order dhcpd recognises a client in) — Claude's call. While the same client holds the same address, its row and id stay across syncs; another client on that address is a new binding with a new id.

`leases` — the current **active** bindings only:

| Column | |
| --- | --- |
| `id` | `lease=<uuidv7>`, assigned when the binding is first seen |
| `address` | IPv4 |
| `client_key` | `uid:<hex>` or `hw:<type>:<mac>` |
| `subnet_id` | the parent subnet's id (`subnet=<uuid>`), a logical reference (below) |
| `statements` | the lease's statement objects (JSON), as parsed |
| `starts`, `ends`, `cltt` | for queries and the grid |
| `first_seen`, `last_seen` | sync times |

**`subnet_id` is a logical reference, not an SQL foreign key** (Dan asked, 2026-12-05). Subnets are not table rows: they live in each revision's model JSON (design §6), so the database cannot enforce the reference. Mooring keeps it right instead:
- At every sync the API sets it from the **deployed** revision (what dhcpd runs): the declared subnet whose network/netmask contains the address. Declared subnets cannot overlap (`S-subnet-overlap` is an error), so there is at most one.
- After every deployment (and rollback or reconcile that changes the deployed revision) the API recomputes `subnet_id` for all rows of `leases`. A renamed subnet keeps its id; a subnet deleted or changed so that the address leaves it yields the new containing subnet or `null`.
- `null` means no declared subnet contains the address: finding `L-unplaced`, never silent.
- `lease_history` rows keep the `subnet_id` they had when they ended, so a subnet's past leases stay queryable after the subnet is gone.
- When Mooring later becomes the DHCP server and subnets move into a table of their own, `subnet_id` becomes a real foreign key with the same values.

`lease_history` — bindings that stopped being active:

| Column | |
| --- | --- |
| all of `leases` | same id |
| `ended_at` | the sync time it left `leases` |
| `end_state` | `expired`, `released`, `free`, `abandoned`, `reset`, or `replaced` (another client took the address), or `gone` (no longer in the file) |

`lease_sync` — one row per accepted snapshot: time, file inode/size/mtime, dhcpd start time, counts, findings (JSON). The latest row is the "leases as of …".

**Active** (Claude's call): the file's last entry for the address says `binding state active` **and** its `ends` is `never` or later than the read time. dhcpd can leave `active` in the file after `ends` until it processes the expiry; Mooring treats such a binding as ended with `end_state` `expired`. Otherwise `end_state` is the state of the file's last entry for that binding (`released`, `free`, `abandoned`, `reset`, `expired`), `replaced` when the address's last entry names another client, `gone` when the file no longer holds the address.

**Matching a binding across snapshots** (Claude's call): same address and (same `uid`, or same hardware address). A client that starts sending a `uid` later keeps its binding and id.

A binding **leaves `leases`** when it stops being active for any reason: it expired, was released, became free, dhcpd abandoned it, or another client took the address (Dan). It moves to `lease_history` with the same id. Free addresses are not stored: the grid computes `pool-free` and `unassigned` (§8).

**`abandoned` is reported**, not only archived: dhcpd marks an address abandoned when something answered on it before handing it out (an address conflict). Finding `L-abandoned` on the address; shown on the grid cell.

**History retention** (Dan): `MOORING_LEASE_HISTORY_DAYS` in the stack's `.env`, read by the API (0 keeps everything; default 90 — Claude's call). Mooring itself prunes `lease_history` rows older than that **after each accepted snapshot** (same transaction) and **when the API starts** — the pattern of `MOORING_AUDIT_RETENTION_DAYS` (leg 8c).

## 6. Components

The Mooring stack stays one compose file (`/dockerdata/mooring/compose.yml`) with three services (Dan: same stack, separate services):

```
mooring-api      /config (rw), /data, helper-run (ro), leases-run (ro), port 18443
mooring-helper   docker.sock, helper-run                     (network: none)
mooring-leases   /config (ro), helper-status (ro), leases-run (stack network, to reach the API)
                 (mooring-helper also mounts helper-status)
```

One `.env`, one `MOORING_VERSION` for all three; `deploy/build.sh` builds three images; the README's delivery, upgrade and backup steps cover the stack as a whole.

### 6.1 `mooring-leases` (new executable, own container — Dan)

Why separate (Dan's call, Claude's reasons): it mounts the config folder **read-only**, so nothing it does can damage `dhcpd.conf` or the leases file; a crash or a runaway on a malformed file leaves the API running; it is the natural home for lease handling when Mooring later serves DHCP. Not in the helper: the helper holds the Docker socket (root-equivalent) and must not parse files others can edit.

- **Watch** (Claude's design, Dan agreed): inotify, in-process (Go, no `inotifywait` tool), on the **folder** `/config`, filtered to the name `dhcpd.leases`, events modify, create, moved-to. Not on the file: dhcpd's rewrite replaces the inode and a file watch would keep following `dhcpd.leases~`. A read starts when the file has been **quiet for 2 s** (debounce; value configurable).
- **Inode**: each read records inode, size, mtime; a changed inode means dhcpd rewrote the file — the snapshot is a full resync either way.
- **Safety net**: every **5 min** compare inode/size/mtime with the last read and read if changed; on an inotify queue overflow or a lost watch, re-establish the watch and read; each such event is recorded on the next sync.
- **dhcpd health gate** (Dan): before pushing, ask the helper (new op `status`, §6.3). While dhcpd is **not running**, file events are not pushed; the table keeps its last state and answers say "dhcpd stopped since …; leases as of …". When dhcpd **starts** (a new start time), read and push: dhcpd loads the file at start and rewrites it, so the mirror holds what dhcpd accepted. Since leg 16b the watcher asks the helper only when it reads; the API triggers that read (read-now) when its dhcpd gate opens and on every `dhcpd-started` event. If the file changed while dhcpd was stopped, the next snapshot carries finding `L-edited-while-stopped`.
- **Push**: the whole parsed set in one call (Dan): `PUT /v1/leases` (§7). It sends **every** IPv4 lease after applying the journal (the last entry per address, any state); the **API** owns the "active" rule and the history moves (Claude's call: one place, one set of tests).
- **Restarts and loops** (Claude's call; changed in leg 16b): a dhcpd start triggers one read, sent by the API on `dhcpd-started` and on the gate opening. The watcher's own start-loop hold (30 s) and its 10 s status poll were removed in leg 16b (B-111); the API's dhcpd gate is the authority on dhcpd's health.
- **TLS to the API** (Claude's call): `https://mooring-api:8443` on the stack network, the API's certificate verified by its **pinned public key** (`MOORING_API_PIN` in the leases env, the same pin operators use with curl), so the service name needs no certificate change.
- **On demand**: listens on `leases-run/leases.sock` (one JSON request per connection, like the helper): `{"op":"read-now"}` reads immediately (no debounce), pushes, and answers with the result. When dhcpd is stopped it reads but does **not** push, and answers with the parsed set as a preview.
- Runs as 1000:1000, read-only root filesystem, no capabilities.
- **Its token** (Claude's call, as tokens are handled today): created once per install by the operator with the `leases` scope (README step, like the first token), stored in `/dockerdata/mooring/.env.leases` (mode 600); upgrades keep it.

### 6.2 `mooring-api`

- Sole writer of `leases`, `lease_history`, `lease_sync` (new migration).
- `PUT /v1/leases` applies a snapshot in one transaction: match bindings by (address, client key) to keep ids; insert new bindings with new ids; move bindings no longer active to history with their end state; record `lease_sync`; prune history; turn the snapshot's findings into lease findings.
- Prunes history on start.
- Forwards `POST /v1/leases/sync` to `leases.sock`.

### 6.3 `mooring-helper`

- New op `{"op":"status"}` → `{running: bool, started_at: <time>, ready: bool}` for the dhcpd container: `started_at` from Docker's container `State.StartedAt`, `ready` = the start marker appears in the logs since then (so a restarted helper needs no memory). Read-only Docker calls.
- **A second socket for it** (Claude's call): `status.sock` on its own volume `helper-status`, serving **only** `status`. `mooring-leases` mounts only that volume; `helper.sock` (test, restart, wait-ready, ddns-log) stays reachable by the API alone. A compromised `mooring-leases` cannot restart dhcpd.

## 7. API

| Method and path | Does |
| --- | --- |
| `PUT /v1/leases` | snapshot from `mooring-leases`: body `{source: {inode, size, mtime, dhcpd_started_at, read_at}, authoring_byte_order, leases: [...], findings: [...]}`. Full replace, idempotent. Refused 409 `stale_snapshot` if `read_at` is older than the latest accepted one. Answer: counts (added, kept, ended, pruned). |
| `GET /v1/leases?subnet=<id>` | active bindings (with `id`, address, client, host name, times, statements) and the sync status (`as_of`, dhcpd state, last findings) |
| `GET /v1/leases/<id>` | one binding, from `leases` or `lease_history` |
| `GET /v1/leases/history?subnet=<id>&since=…` | ended bindings |
| `POST /v1/leases/sync` | on-demand read through `mooring-leases`; waits up to ~10 s; answers what was read and stored, or the preview when dhcpd is stopped; 503 `leases_unavailable` (with the last good sync time) when `mooring-leases` does not answer |
| `GET /v1/subnets/<id>/grid` | the grid data (§8) |

Lease findings are derived from the latest accepted snapshot and the deployed revision, never stored as a list to acknowledge: a finding clears when the next snapshot no longer has it (Claude's call). They appear in the leases answers and on the drift page: `L-abandoned`, `L-clash` (an active binding on an address that the **deployed** revision reserves for another client; the host's identity is compared the way dhcpd matches hosts: its `dhcp-client-identifier` against the lease's `uid` if the host has one, else its hardware address against the lease's), `L-unplaced` (address in no declared subnet), `L-edited-while-stopped`, `L-stale` (no accepted snapshot for longer than the safety-net period while dhcpd runs), `L-unstored` (v6, OMAPI host/group, failover state, server-duid), `L-unknown`.

**Token scope** (Claude's call): tokens have no scopes today. Add a scope to tokens; `mooring-leases`' token may call only `PUT /v1/leases`. Existing tokens keep full access.

Automated sync: after a deployment restarts dhcpd, the health gate triggers a read by itself (new start time); `POST /v1/leases/sync` is for the operator, the web button and scripts.

## 8. The grid

`GET /v1/subnets/<id>/grid` returns one entry per address of the subnet: address, and every category that applies:

- `network`, `broadcast`;
- `static` / `reservation` (ns10 profile ranges; other profiles: none);
- `pool` (with the pool's id);
- `reserved` (host id and name) — a fixed address;
- `leased` (lease id, client, host name, ends) — an active binding;
- `pool-free` — in a pool with no active binding (dhcpd may hand it out at any moment);
- `unassigned` — no host, no active binding, in no pool (Dan, 2026-12-05: two distinct states, two colours);
- flags: `clash` (leased by another client than the one reserved), `abandoned`, `outside-range` (a reservation outside the reservation range).

Computed on request from the leases table and a revision: the **draft head** by default, so a planned reservation already shows (marked `pending` when the deployed revision lacks it), or `?revision=deployed`. The `clash` flag is always judged against the deployed revision, as `L-clash` is (Claude's call). `subnet_id` and the grid's subnet are the declared subnet containing the address; declared subnets cannot overlap (`S-subnet-overlap` is an error), and a shared network's subnets each have their own grid.

Web (subnet page `/subnets/<id>`): a grid section — 16×16 cells for a /24, colour per main category, a legend, cell detail on hover/click, the "leases as of …" line and a **Read leases now** button. Clicking (Dan, 2026-12-05): an **unassigned** cell in the reservation range opens the new-reservation form with the **IP field already filled in** with that address, and the subnet as its parent; an unassigned cell in the static range does the same, with the form warning "outside the reservation range" (as `ns10-range` does); pool cells, reserved and leased cells, network and broadcast are not clickable for a new reservation (they show their detail). On ns10 the ranges are disjoint (static .2–.19, reservation .20–.150, pool .151–.253 on VLAN 30/40), so `pool-free` and `unassigned` never meet. Subnets larger than /24: a range-by-range summary instead of cells (Claude's call; none on ns10 today). Look and layout: mockups before the plan (frontend design rules).

A **leases view** on the same page lists the subnet's active bindings and, collapsed, its recent history.

## 9. Approaches considered

Where the watcher lives:
- **A. In the API process** — simplest, one process; but a watcher bug can take the API down, and file-watching code runs with the read-write config mount.
- **B. Own executable and container, `mooring-leases`** — **chosen** (Dan): read-only mount, fault isolation, home for the future DHCP server; costs a third image/service and a small socket protocol.
- **C. In the helper** — rejected: the most privileged process would parse an editable file.

How the table is kept fresh:
- **Read on request, no table** — always exact, no sync; rejected by Dan: the table is to become the source of truth.
- **Mirror table fed by snapshots** — **chosen**, with history on top.

Watching:
- **inotify on the folder + inode check + 5-min safety net** — chosen.
- inotify on the file with re-arm on rename — rejected: a gap between dhcpd's two renames needs retry logic, easy to get wrong.
- Polling only — rejected: slower and wasteful.

Lease identity:
- **Per binding** (address + client) — chosen (Dan): stable ids per device, history falls out naturally, matches a DHCP server's own model.
- Per address — rejected: the id says nothing about the device.

## 10. Left to the builder

- Go inotify library (`golang.org/x/sys/unix` directly or `fsnotify`).
- Exact JSON shapes, OpenAPI, migration layout, finding wording (with dhcpd source cites).
- Grid response compaction (runs of equal cells) if it helps the web.
- The e2e harness: a fake dhcpd container writing a leases file, rewrites and restarts.

## 11. Open points for Dan

- None blocking. Defaults chosen by Claude, to confirm while reading: client key uid-else-hardware; history default 90 days; debounce 2 s; safety net 5 min; token scopes added; grid for subnets larger than /24 as a summary.
