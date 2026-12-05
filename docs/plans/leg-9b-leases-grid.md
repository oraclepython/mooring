# Leg 9b — leases mirror and free-address grid: implementation plan

> **For agentic workers:** subagent-driven (skill `mooring-brief`): each task gets a brief in `.superpowers/sdd/leg-9b-leases-grid/`, a sonnet implementer, and controller verification. Steps use checkbox syntax.

**Goal:** mirror dhcpd's active leases into Mooring (with history), watched by a new read-only `mooring-leases` service, and show every subnet's addresses on a grid that can start a reservation.

**Architecture:** a pure parser package `internal/leases`; the API owns three new tables and the snapshot rule (`PUT /v1/leases`); `mooring-leases` (new binary, own container, `/config` read-only) watches the folder with inotify, gates on dhcpd health via a new helper `status` socket and pushes whole snapshots; the grid is computed on request.

**Tech stack:** Go (ent + atlas migrations, modernc sqlite), `golang.org/x/sys/unix` inotify, SvelteKit web, Docker compose.

**Spec:** [`docs/design/2026-12-05-leases-and-grid-design.md`](../design/2026-12-05-leases-and-grid-design.md) (approved by Dan 2026-12-05). Leg notes: [`docs/design/leg-9b-leases-grid.md`](../design/leg-9b-leases-grid.md).

## Global constraints

- Synthetic ids everywhere: leases `lease=<uuidv7>`; names never in URIs.
- The API is the only writer of the SQLite database.
- `mooring-leases` mounts `/config` read-only; never writes `dhcpd.leases`.
- dhcpd source of truth for syntax: ISC DHCP 4.4.3-P1 `server/confpars.c` (`parse_lease_declaration` 3133, `parse_failover_state_declaration` 1210, `parse_authoring_byte_order` 1429, `parse_lease_id_format` 1486, `parse_statement` 356) and `server/db.c` (`write_lease`, `write_ia`); cite them in findings and catalogue entries. Source: `downloads.isc.org/isc/dhcp/4.4.3-P1/dhcp-4.4.3-P1.tar.gz`, sha256 `0ac416bb55997ca8632174fd10737fd61cdb8dba2752160a335775bc21dc73c7`, never committed.
- Defaults (design §11, Claude's calls): `MOORING_LEASE_HISTORY_DAYS` 90 (0 keeps all); debounce 2 s; safety net 5 min; start-loop window 30 s; on-demand wait 10 s.
- Gate per task: `scripts/gate.sh` (`--web` when web/ or openapi.json change); Go e2e (`MOORING_E2E=1 go test ./deploy/e2e -count=1`) at Tasks 5 and 7.

## Review focus

1. A leases file read mid-append (cut-off last entry) — retried, never a parse error or an emptied table.
2. dhcpd's periodic rewrite (inode change, `dhcpd.leases~`) — watch survives, full resync, no duplicate bindings.
3. A binding marked `active` with `ends` in the past — treated as ended (`expired`), not shown as leased.
4. A device that starts sending a `uid` — same binding, same id (matched by hardware).
5. dhcpd stopped, file edited by hand — nothing pushed; on start, one read; finding `L-edited-while-stopped`.

## Tasks

### Task 1 — Leases parser (`internal/leases`)
Pure package, no I/O. `Parse(src []byte) (*File, error)` on the conf lexer: every top-level declaration and every lease statement (design §4, source keyword list in the brief) as objects; the journal applied (last entry per address); a cut-off final entry reported as `Truncated` (not an error); unknowns as findings with line numbers. Typed accessors for state, times (default/epoch/never), uid, hardware, client host name. Tests: fixtures per statement form, journal, truncation, v6/OMAPI/failover findings, a real-shaped ns10 sample (synthetic MACs).

### Task 2 — Store: lease tables and token scopes (`internal/store`)
Ent schemas + atlas migration 0008: `leases`, `lease_history`, `lease_sync` (design §5) and `tokens.scope` (`""` = full, `leases` = `PUT /v1/leases` only). Store methods for snapshot apply (one transaction), history prune, subnet recompute, reads. `mooring-api token create -scope leases`; auth enforces scope.

### Task 3 — API: snapshots, reads, findings (`internal/api`)
`PUT /v1/leases` (active rule, matching, history moves, `subnet_id` from the deployed revision, prune, `stale_snapshot` 409), prune on start, recompute after deploy/rollback/reconcile; `GET /v1/leases`, `/v1/leases/{id}`, `/v1/leases/history`; lease findings `L-*` (design §7); OpenAPI.

### Task 4 — Helper `status` on `status.sock` (`internal/helperproto`, `cmd/mooring-helper`)
Op `status` → `{running, started_at, ready}` from Docker `State.StartedAt` and the start marker since then; a second listener `status.sock` (volume `helper-status`) that serves only `status`; `helper.sock` unchanged.

### Task 5 — `mooring-leases` (`cmd/mooring-leases`, `internal/leasewatch`, deploy)
Folder inotify watch with name filter, 2 s debounce, inode/size/mtime record, 5-min safety net, overflow re-arm; health gate and start-loop window; push `PUT /v1/leases` over TLS with pinned key; `read-now` socket (`leases.sock`, volume `leases-run`), preview when dhcpd stopped. Dockerfile target, `build.sh` three images (output: three tags, three IDs), compose service, `.env.example`, README sections (install token, `.env.leases`, upgrade). Go e2e green.

### Task 6 — Sync and grid API, web (`internal/api`, `web`)
`POST /v1/leases/sync` (forward to `leases.sock`, 10 s, 503 `leases_unavailable`); `GET /v1/subnets/{id}/grid` (categories and flags, design §8, draft default, `?revision=deployed`, clash vs deployed). Web subnet page: grid section (layout in leg notes §2), leases list + history, "leases as of" line, **Read leases now**; unassigned cell → `/reservations/new?address=<ip>&parent=<subnet id>` with the IP field prefilled; drift page lists lease findings.

### Task 7 — End-to-end (`deploy/e2e`)
Compose e2e with the three services and a fake dhcpd that writes a leases file: append → table updated; rewrite (rename) → resync; dhcpd stopped + edit → nothing pushed, start → one read + finding; `POST /v1/leases/sync`; grid shows leased and unassigned cells.
