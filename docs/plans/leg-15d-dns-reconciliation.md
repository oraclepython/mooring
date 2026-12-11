# Leg 15d: DNS reconciliation — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`). Steps use checkbox (`- [ ]`) syntax.

**Goal:** Mooring keeps the A and PTR records of active reservations right in
the DHCP zones. It writes what is missing or wrong, removes its own
leftovers, reports what it must not touch, and records every change in the
history.

**Architecture:**
- `internal/dnsclient` speaks RFC 2136 and AXFR with TSIG (`miekg/dns`).
- `semantic.DNSDesired` computes the wanted records from the applied model.
- `internal/dnsrec` has a pure planner (desired + owned + observed + leases →
  actions) and a runner. The runner takes jobs from a stored queue while the
  dhcpd-ready gate is open, executes them with conditional updates, and
  records history, findings and owned records.
- The API wires the triggers (applied deployment, `dhcpack`, lease end,
  start, daily) and serves `/v1/dns…`. A web DNS page shows status and
  findings.

**Tech stack:** Go (`github.com/miekg/dns`, ent + Atlas migration 0013),
Svelte 5 + TypeScript, vitest. Types flow from OpenAPI to `schema.d.ts`.

**Spec:** `docs/design/2026-12-08-dns-lifecycle-design.md` §2, §4.6, §5.4,
§6, §7, §13, §14. Rulings 15d-1..15 are in
`docs/design/leg-15d-dns-reconciliation.md` §2. They are binding and are not
repeated here.

**Parts:** 15d-1 = Tasks 1–4 (no DNS writes possible yet). 15d-2 = Tasks 5–7.
15d-3 = Tasks 8–9. All on one branch, `leg/15d-dns-reconciliation`.

## Global constraints

- **Dan's rules:**
  - D1–D7 (design §2).
  - No silent failures: every refused, failed or skipped DNS action ends as a
    finding, a job `last_error` or a log line at WARN or ERROR, and is shown
    on the DNS page.
  - No polling: a timer exists only for a job's `not_before` and for the
    daily safety net (`MOORING_DNS_SWEEP_HOURS`).
  - Synthetic ids in URIs.
  - Never print the TSIG secret or tokens.
- **Scope of writes:**
  - Only the zones declared in the applied config (`zone` blocks).
  - Only A and PTR records.
  - Only names under those zones.
  - Never SOA or NS records.
  - Never the draft's model.
- **Writes are off by default:** `MOORING_DNS_WRITES` (`off` | `on`, default
  `off`; any other value refuses to start). When off, the planner still runs
  and would-be writes become findings of kind `would_write` /
  `would_remove`.
- **Env:**
  - `MOORING_DNS_SWEEP_HOURS`: 1–168, default 24.
  - `MOORING_DNS_PORT`: 1–65535, default 53; for tests.
  - Invalid values refuse to start, with the variable's name in the error.
- **Every update is conditional:**
  - Add: prerequisite "name has no RRset of that type", or "has exactly the
    old value" for an overwrite.
  - Remove: prerequisite "RR with that exact value exists".
  - The degraded mode (ruling 15d-9) is the only exception, and it re-queries
    afterwards.
- **History entries:** shape as in ruling 15d-12. `cause: "dns"`.
  `GET /v1/history`'s `cause` accepts `dns`.
- **Finding kinds**, a closed set:
  - `missing_written`, `wrong_overwritten`, `leftover_removed`
  - `would_write`, `would_remove` (writes off)
  - `dynamic_mismatch`, `dynamic_leftover_removed`
  - `reserved_name_conflict`
  - `unattributed`, `untracked`
  - `changed_meanwhile`
  - `zone_unreachable`, `transfer_refused` (degraded), `update_refused`
  - Each finding has a synthetic id `dns-finding=<uuid>`, zone, name, type,
    value, kind, detail, first_seen, last_seen, resolved_at.
- **Endpoints:**
  - `GET /v1/dns` answers `{writes: "on"|"off", gate: {open, reason}, zones:
    [{name, server, mode: "transfer"|"per-name", last_check, last_error}],
    queue: {pending, failing, next_due}, last_sweep}`.
  - `GET /v1/dns/findings`:
    - Filters `kind`, `zone`, `open` (default `true` = unresolved only).
    - Cursor paging as `/v1/dhcp-events` (`limit` 1..500, default 100,
      `next` "" at the end).
  - `POST /v1/dns/findings/{id}/remove`:
    - Only for `unattributed` and `dynamic_mismatch` findings, else 422
      `remove_unsupported`.
    - Enqueues a `remove` job and answers 202 `{job_id}`.
    - With writes off: 409 `writes_off`.
    - Unknown id: 404 `not_found`.
  - `POST /v1/dns/sweep` enqueues a full sweep: 202 `{job_id}`.
  - Errors use the Problem shape.
- **Web:** a "DNS" sidebar item after "History". It holds:
  - a status block;
  - a findings table (kind, zone, name, type, value, first/last seen, detail);
  - Remove (behind Confirm) on the findings that allow it;
  - "Check now" (sweep).

## Review focus

1. **Renamed or re-IP'd reservation:** after the next deployment, the old A
   and old PTR are gone and the new ones exist. One history entry per record
   change. Nothing else in the zone is touched. Tests in Tasks 3 and 6;
   e2e in Task 9.
2. **A record Mooring never owned that matches nothing:** reported
   `unattributed`, never removed, even when it sits on a reserved name's old
   address. Tests in Task 3.
3. **dhcpd changed the record between read and write:** the prerequisite
   fails, the runner re-reads and decides again, and a second refusal is a
   finding, never an overwrite. Tests in Tasks 1 and 6.
4. **Gate closed (deploying, dhcpd died):** jobs wait in the store and
   survive a restart; nothing is sent. They run once the gate opens.
   Tests in Tasks 5 and 6.
5. **Writes off:** not one UPDATE message reaches the server. The findings
   show what would have been done. Test in Task 6 (the fake server counts
   UPDATE messages); e2e in Task 9.

---

### Task 1: `internal/dnsclient` — AXFR, query, conditional update with TSIG

**Files:** `internal/dnsclient/client.go`, `client_test.go`; `go.mod`
(`github.com/miekg/dns`).

**Interfaces (produces):**

```go
type Key struct{ Name, Algorithm, Secret string } // algorithm as dhcpd spells it, e.g. hmac-sha256, hmac-md5
type Record struct{ Name, Type, Value string; TTL uint32 } // Name and PTR Value fully qualified, lower case, trailing dot; A Value dotted quad
type Client struct{ Server string; Port int; Key Key; Timeout time.Duration }
func (c *Client) Transfer(ctx context.Context, zone string) ([]Record, error) // A and PTR only
func (c *Client) Query(ctx context.Context, name, typ string) ([]Record, error)
type Change struct{ Zone string; Absent []Record /* name+type must have no RRset */; Present []Record /* exact RR must exist */; Delete, Add []Record }
func (c *Client) Update(ctx context.Context, ch Change) error
var ErrPrereq, ErrTransferRefused, ErrUpdateRefused, ErrTSIG error // wrapped with the rcode text
```

**Tests first:** in-process `miekg/dns` server on 127.0.0.1 with a TSIG
secret, holding one zone.
- `TestTransfer` returns only A and PTR records, normalised.
- `TestTransferRefused` → `ErrTransferRefused`.
- `TestUpdateAddDelete`: an add with Absent, a delete with Present.
- `TestUpdatePrereqFails` → `ErrPrereq` (YXRRSET and NXRRSET both map to it).
- `TestTSIGWrongKey` → `ErrTSIG`.
- `TestAlgorithms`: hmac-md5, hmac-sha256.
- `TestSecretNotInErrors`: error texts never contain the secret.
- `TestTimeout`.

Gate: `scripts/gate.sh`. Commit `dnsclient: AXFR, query and conditional updates with TSIG (leg 15d)`.

### Task 2: Desired state — `semantic.DNSDesired` and zone settings

**Files:** `internal/conf/semantic/dnsdesired.go`, `dnsdesired_test.go`.

**Interfaces:**

```go
type DesiredRecord struct{ HostID string; Record dnsclient.Record; Zone string } // forward and reverse
type Untracked struct{ HostID, Name, Reason string }
type ZoneConf struct{ Name, Primary, KeyName string } // from zone blocks, names fully qualified
func DNSDesired(m *model.Model) ([]DesiredRecord, []Untracked, error)
func DNSZones(m *model.Model) []ZoneConf
```

- Reuse `Effective`, `facts` and the name rules of `DDNSZones`
  (`zones.go:31-172`). Do not duplicate them: extract the shared name
  computation into one helper that both use.
- Forward: `<ddns-hostname>.<ddns-domainname>`. Reverse: under
  `ddns-rev-domainname`, else `in-addr.arpa`.
- Each record goes into the longest declared zone that covers it.
- TTL per ruling 15d-4.
- Untracked reasons, exact strings: `no fixed address`,
  `fixed address is a name`, `DDNS off`, `no zone covers the name`,
  `computed at run time`.

**Tests first:**
- one host, both records;
- two fixed addresses give 2 A + 2 PTR;
- wired and wifi subnets with their own domains;
- each untracked reason;
- longest zone wins;
- a `ddns-ttl` value;
- a host renamed but with `ddns-hostname` kept uses the ddns-hostname.

Gate: `MOORING_DHCPD=1 scripts/gate.sh`. Commit `semantic: desired DNS records of reservations (leg 15d)`.

### Task 3: Planner — `internal/dnsrec.Plan` (pure)

**Files:** `internal/dnsrec/plan.go`, `plan_test.go`.

**Interfaces:**

```go
type Lease struct{ Address, Name string; Active bool; EndedAt time.Time; MAC string }
type Owned struct{ Zone, Name, Type, Value, HostID string } // a record Mooring manages (ruling 15d-2); the store keeps the same fields (Task 5)
type PlanInput struct {
    Zone      string
    Desired   []semantic.DesiredRecord // this zone's
    Owned     []Owned                  // this zone's
    Observed  []dnsclient.Record       // AXFR result, or per-name results in degraded mode
    Leases    []Lease
    Now       time.Time
    Grace     time.Duration            // 60 min (ruling 15d-6)
    PerName   bool                     // degraded: no unattributed findings
}
type Action struct {
    Kind   string // write | overwrite | remove | report
    Reason string // a finding kind from the Global constraints
    HostID string
    Old, New *dnsclient.Record
    MAC    string // reserved_name_conflict
}
func Plan(in PlanInput) []Action // deterministic: sorted by name, type, value
```

**Tests first:** one table test per row of design §6.3, plus these:
- an owned record that is no longer desired → remove;
- a never-owned record that matches nothing → report `unattributed`;
- a dynamic ended lease within the grace → nothing;
- a dynamic ended lease past the grace → remove (`dynamic_leftover_removed`);
- a newer active lease cancels the removal;
- a `dyn-` name with no lease past the grace → remove;
- a reserved name held by a dynamic device → overwrite +
  `reserved_name_conflict` with the MAC;
- DHCID, TXT and SOA records are ignored;
- `PerName` gives no `unattributed`;
- an empty zone with desired records → writes;
- desired == observed → no actions.

Gate: `scripts/gate.sh`. Commit `dnsrec: plan DNS actions per zone (leg 15d)`.

### Task 4: Probe command — `mooring-api dns-probe`

**Files:** `cmd/mooring-api/dnsprobe.go`, test;
`deploy/README.md` §8b or a new §8c "DNS probe".

- Reads the applied revision from the store (no API needed).
- For each `semantic.DNSZones` entry, it does an AXFR with the zone's key
  through `dnsclient`.
- One line per zone: `zone <name> server <addr>: ok, <n> A, <m> PTR` or
  `zone <name> server <addr>: <error>`.
- Exit code 0 if all are ok, 1 otherwise.
- It never prints a record or the secret.

**Tests first:**
- against the Task 1 fake server: one zone ok, one refused → output lines
  and exit code 1;
- the output does not contain the secret.

Gate: `scripts/gate.sh`. Commit `api: dns-probe command (leg 15d)`.

---

### Task 5: Store — DNS jobs, findings, owned records

**Files:** `internal/store/ent/schema/{dnsjob,dnsfinding,dnsowned}.go`;
migration `0013_dns.sql` (`go run ./gen -dir migrations -name dns` in
`internal/store`); `internal/store/dns.go` and its test; the `Store`
interface.

**Interfaces:**

```go
type DNSJob struct{ ID, Kind, Target, LastError string; NotBefore, Created time.Time; Attempts int }
func (s *SQLite) DNSJobEnqueue(ctx, j DNSJob) (DNSJob, error) // merges with a pending job of the same Kind+Target: keeps the earlier NotBefore, returns it
func (s *SQLite) DNSJobNext(ctx, now time.Time) (DNSJob, bool, error) // earliest NotBefore <= now
func (s *SQLite) DNSJobDone(ctx, id string) error
func (s *SQLite) DNSJobFailed(ctx, id, lastErr string, retryAt time.Time) error
func (s *SQLite) DNSJobs(ctx) ([]DNSJob, error)
type DNSFinding struct{ ID, Zone, Name, Type, Value, Kind, Detail, HostID string; FirstSeen, LastSeen time.Time; ResolvedAt *time.Time }
func (s *SQLite) DNSFindingUpsert(ctx, f DNSFinding) (DNSFinding, error) // key: zone+name+type+value+kind; keeps FirstSeen, clears ResolvedAt
func (s *SQLite) DNSFindingsResolveExcept(ctx, zone string, keep []string, at time.Time) error // resolves the zone's open findings not in keep
func (s *SQLite) DNSFindings(ctx, q DNSFindingQuery) ([]DNSFinding, error) // newest LastSeen first, cursor
func (s *SQLite) DNSFindingGet(ctx, id string) (DNSFinding, error)
type DNSOwned struct{ Zone, Name, Type, Value, HostID string }
func (s *SQLite) DNSOwnedSet(ctx, zone string, rs []DNSOwned) error // replaces the zone's set, one tx
func (s *SQLite) DNSOwned(ctx, zone string) ([]DNSOwned, error)
```

**Tests first:**
- enqueue merge;
- next by time;
- failure and retry;
- jobs survive a store reopen;
- finding upsert keeps FirstSeen;
- resolve-except;
- paging;
- owned set replace;
- migration test with 0013.

Gate: `scripts/gate.sh`. Commit `store: DNS jobs, findings and owned records (leg 15d)`.

### Task 6: Runner — `internal/dnsrec.Runner`

**Files:** `internal/dnsrec/runner.go`, `runner_test.go`.

**Interfaces:**

```go
type Runner struct {
    Store   store.Store
    Applied func(ctx) (*model.Model, error)          // the applied revision's model (with secrets)
    GateOpen func() bool
    Client  func(z semantic.ZoneConf, key dnsclient.Key) DNS // dnsclient.Client in production; fake in tests
    Writes  bool
    Port    int
    Hub     *events.Hub
    Log     *slog.Logger
    Now     func() time.Time
}
type DNS interface{ Transfer(...); Query(...); Update(...) } // dnsclient.Client's methods
func (r *Runner) Enqueue(ctx, kind, target string, notBefore time.Time) (store.DNSJob, error) // also wakes the worker
func (r *Runner) GateChanged(open bool)                                                  // wakes the worker on open
func (r *Runner) Run(ctx context.Context)                                                 // worker; returns on ctx done
```

- **Worker loop:** while the gate is open, take `DNSJobNext` and execute it.
  When nothing is due, sleep until the next `NotBefore` (one timer), or until
  `Enqueue` or `GateChanged(true)` wakes it.
- **Job kinds:**
  - `sweep`: target is a zone name, or `""` for all zones.
  - `host`: target is a host id; checks that host's names in their zones,
    per name.
  - `dynamic`: target is an address; due at `ended_at + grace`.
  - `remove`: target is a finding id.
- **Execution per zone:**
  1. Read: AXFR, or per-name in degraded mode.
  2. `Plan`.
  3. For each action, a conditional update (writes on), or a `would_*`
     finding (writes off).
  4. Upsert the findings and resolve the others.
  5. `DNSOwnedSet(desired)` after a successful sweep.
- On `ErrPrereq`: re-read that name and plan again once. A second refusal
  gives `changed_meanwhile`.
- **History:** one `store.RecordHistory` per executed write or removal
  (ruling 15d-12). A failed history write is logged at ERROR and gives a
  `detail` on the finding; it never undoes the DNS write.
- Publish SSE `dns` `{zone, actions, findings}` after each job.
- **On failure:** `DNSJobFailed` with back-off 1, 2, 4 … 60 min; WARN log.
  Each failure is visible in `DNSJobs`.
- **Secrets:** the key comes from `live.KeySecretList(applied)` by key name.
  It is never logged.

**Tests first** (fake DNS implementing the interface; it counts updates):
- a sweep writes a missing A and PTR (writes on), with history entries
  `by: automatic`, `actor: mooring`, cause `dns`;
- writes off → zero `Update` calls and `would_write` findings;
- gate closed → the job stays pending; `GateChanged(true)` runs it;
- prereq refused once → re-read → success; twice → `changed_meanwhile`;
- transfer refused → per-name mode, status degraded;
- DNS unreachable → `last_error`, retry time, the job kept;
- a rename (owned old name, new desired) → remove old, add new;
- the secret appears nowhere in logs, findings or history;
- `Run` stops on ctx cancel.

Gate: `scripts/gate.sh`. Commit `dnsrec: runner with stored queue, gate and history (leg 15d)`.

### Task 7: Triggers and wiring

**Files:**
- `cmd/mooring-api/main.go`
- `internal/api/server.go` (Config: `DNSWrites`, `DNSSweepHours`, `DNSPort`)
- `internal/dhcpsub/sub.go` (an `OnEvent func(dhcpevent.Event)` field,
  called after the event is stored)
- the lease-sync path that calls `LeasesApply` (find it with
  `grep -rn LeasesApply internal cmd --include=*.go`)
- `internal/api/dns_wiring_test.go`

**Wiring:**
- One `dnsrec.Runner`, started with `bg.run` after the gate exists.
- `GateOpen` reads `gate.State().Open`. The gate's `OnChange` also calls
  `runner.GateChanged`. That is safe: it must not call gate operations
  (15b note).
- **Triggers:**
  - `pipe.OnApplied`: enqueue `sweep` for each zone that holds a name of a
    changed host (from `a.Before` and `a.After` via `DNSDesired`). An applied
    change touching no host names enqueues nothing.
  - `OnEvent`: for a `dhcpack`, `ddns-update` or `ddns-failure` whose IP
    (or name) belongs to a reserved host, enqueue `host` with that host id.
    This is the check of what dhcpd wrote (design §6.4, verification).
  - Lease sync: for each ended dynamic lease, enqueue `dynamic` for its
    address with `not_before = ended_at + 60 min`.
  - Start: enqueue `sweep ""`.
  - Daily: a timer every `DNSSweepHours` enqueues `sweep ""`.
- **Env parsing and tests:** valid and invalid values for the three
  variables. An invalid value refuses to start.

**Tests first:**
- an applied deployment renaming a host enqueues a sweep of its zones;
- a `dhcpack` for a reserved IP enqueues `host`, and for an unreserved IP
  nothing; a `ddns-failure` for a reserved name enqueues `host`;
- an ended lease enqueues `dynamic` at ended+60 min;
- the env refusals.

Gate: `scripts/gate.sh`. Commit `api: DNS triggers and runner wiring (leg 15d)`.

---

### Task 8: API — `/v1/dns`, findings, remove, sweep; history cause `dns`

**Files:**
- `internal/api/dns.go` and its test
- `internal/api/history.go` (`cause` accepts `dns`)
- `internal/api/openapi.json`, `web/src/lib/api/schema.d.ts`
- `deploy/compose.yml`: pass the three variables, each optional
- `deploy/README.md`:
  - §1: the env text;
  - §11 "Upgrade to leg 15d":
    - migration 0013, so a rollback needs the data backup;
    - writes stay off;
    - after the upgrade, run `docker compose exec mooring-api mooring-api
      dns-probe` with Dan's go;
    - read `GET /v1/dns/findings`;
    - Dan sets `MOORING_DNS_WRITES=on` and restarts the API with his go.

**Handlers:** as in the Global constraints. Patterns:
- list, paging and codes: `internal/api/dhcpevents.go`;
- 404: `internal/api/history.go`.

The token scope matches `/v1/dhcp-events`; the leases token is refused.

**Tests first:**
- status shape with writes off and with writes on;
- findings filters and paging;
- remove of `unattributed` → 202 and a `remove` job enqueued;
- remove of other kinds → 422 `remove_unsupported`;
- writes off → 409 `writes_off`;
- unknown id → 404;
- sweep → 202;
- `cause=dns` accepted by `/v1/history`;
- the OpenAPI route test.

Gate: `scripts/gate.sh --web`. Commit `api: /v1/dns status, findings, remove, sweep (leg 15d)`.

### Task 9: Web DNS page; e2e

**Files:**
- `web/src/routes/dns/+page.svelte` and its test
- `web/src/lib/components/Sidebar.svelte` and its test
- `deploy/e2e/dns_test.go`

**Web:**
- The page holds a status block (writes on/off, gate, zones with mode and
  last error, queue).
- It holds a findings table with filters (kind, zone, open) and paging, with
  a request counter so stale answers are dropped.
- Remove sits behind Confirm and is shown only for `unattributed` and
  `dynamic_mismatch`. It is disabled with a note when writes are off.
- "Check now" posts a sweep.
- The page refreshes on the SSE `dns` event.
- Errors are shown with ProblemList.

**e2e `TestDNSEndToEnd`:**
- The test host runs an in-process `miekg/dns` server with the e2e key,
  bound to the bridge gateway on a free port.
- The API gets `MOORING_DNS_PORT=<port>` and `MOORING_DNS_WRITES=on`.
- Steps:
  1. Import a config with a reservation `dns01` (with DDNS and zones as
     `e2eDDNSConf`).
  2. The start sweep writes A and PTR. Assert this on the fake server.
  3. Rename and re-IP `dns01`, then deploy. The old records are removed and
     the new ones written; `GET /v1/history?cause=dns` shows the entries.
  4. Put an unattributed A on the fake server, then run `POST /v1/dns/sweep`.
     It is reported, not removed.
- A second run with `MOORING_DNS_WRITES=off`: the fake server sees zero
  UPDATE messages.

**Gate:** `MOORING_DHCPD=1 DOCKER_CONTEXT=default scripts/gate.sh --web`,
plus `MOORING_E2E=1 DOCKER_CONTEXT=default go test ./deploy/e2e/ -run TestDNSEndToEnd -count=1`.

Commit `web, e2e: DNS page and end-to-end reconciliation (leg 15d)`.
