# Leg 15d: DNS reconciliation — notes

Status: plan approved by Dan 2026-12-10 ("approve 15d implement it"); in build.
Design: `docs/design/2026-12-08-dns-lifecycle-design.md` §2 (D1–D7), §4.6,
§5.4, §6, §7, §13 #3/#9/#11/#13, §14 #2/#3.
Plan: `docs/plans/leg-15d-dns-reconciliation.md`. Branch
`leg/15d-dns-reconciliation` from main 8d32463.

## 1. Scope

Mooring keeps the A and PTR records of active reservations right in the four
DHCP zones, over the channel dhcpd uses (RFC 2136 + AXFR, TSIG with the
zone's key from the applied config). It computes the desired records from
the applied config, compares them with the zones, writes or removes with
conditional updates, reports what it must not touch, and records every write
in the change history (`by: automatic`, `actor: mooring`, cause `dns`).
Work waits in a stored queue until the dhcpd-ready gate is open (moved here
from 15b, ruling 15b-18). An API and a web "DNS" page show status, findings
and a Remove action (§14 #2).

Not in 15d (15e): watches, last seen, stale/delete of reservations,
automatic deployments, the lifecycle settings API and page, the generic
notification list (§14 #3). 15d reports through findings, the DNS page and
an SSE event.

Three parts, built in order on one branch:
- 15d-1 core, no writes to DNS: probe, DNS client, desired state, planner.
- 15d-2 execution: store (queue, findings, owned records), runner, triggers.
- 15d-3 API, web, e2e.

## 2. Rulings (Claude's calls, plan 2026-12-11)

- 15d-1: **Writes start off.** `MOORING_DNS_WRITES` = `off` (default) or
  `on`. Off = report-only: every check runs and its writes appear as
  findings "would write …", nothing is sent. Dan turns writes on on ns10
  after looking at the report (an outward action on his DNS).
- 15d-2: **Owned records.** Mooring stores the A/PTR records it manages
  (desired at the last successful check, per reservation id). A record in a
  zone that Mooring owned and that is no longer desired is a leftover
  (rename, renumber, delete) and is removed; one that Mooring never owned and
  that matches nothing is reported only (design §2). Seeded from the first
  sweep's desired set, so nothing is removed for history before 15d.
- 15d-3: **Records handled:** A and PTR only. DHCID/TXT records dhcpd writes
  are ignored (neither compared nor reported). SOA/NS/other types are never
  touched.
- 15d-4: **TTL** of a Mooring write = what dhcpd would use for a static
  host: the effective `ddns-ttl` when set, else the value from
  `server/ddns.c` for fixed-address hosts (the builder confirms it against
  the pinned dhcpd source and pins it in a test).
- 15d-5: **Several fixed addresses:** one A per address and one PTR per
  address (design §13 #9, second sentence). No fixed address, a host name
  instead of an address, DDNS off, or no zone covering the name: not
  tracked, one finding each (`untracked`).
- 15d-6: **Dynamic names** are `dyn-<a>-<b>-<c>-<d>.<domain>` (D7, 15a). An
  active lease: records only checked; mismatch reported. Ended lease: after
  the grace (60 min, fixed in 15d; configurable in 15e's settings) a
  leftover A/PTR for that address or name is removed. The grace is measured
  from the lease history's `ended_at` (survives restarts, §13 #13); a newer
  lease for the address or name cancels it.
- 15d-7: **Conflict:** a dynamic device holding a reserved name → the
  reservation's records are written back and a finding names the MAC.
- 15d-8: **Prerequisite refused** (RFC 2136 YXRRSET/NXRRSET): re-read the
  name and plan again, once per job; a second refusal is a finding
  (`changed_meanwhile`), never a blind overwrite.
- 15d-9: **Degraded mode** (§13 #3): if AXFR is refused for a zone, that
  zone is checked per name (A and PTR queries for the desired and owned
  names), unattributed records cannot be seen there, and status says
  `degraded`. If update prerequisites are refused as unsupported, writes go
  unconditional followed by an immediate re-query. Both are shown on the DNS
  page.
- 15d-10: **Triggers:** applied deployment (OnApplied) → a sweep of the
  zones the change touched; `dhcpack` event of a reserved host → a host
  check; lease end → a dynamic check due at `ended_at + grace`; start → full
  sweep; daily safety-net sweep, `MOORING_DNS_SWEEP_HOURS` (default 24,
  accepted 1–168). No other timer.
- 15d-11: **Queue:** stored jobs `{id, kind (sweep|host|dynamic|remove),
  target, not_before, attempts, last_error}`; one worker; runs only while
  the gate is open and `not_before` has passed; duplicate pending jobs for
  the same kind+target merge. A job that fails (DNS unreachable) retries with
  back-off 1, 2, 4 … 60 min and is visible on the DNS page; never dropped
  silently.
- 15d-12: **History entries** for every write or removal: entity = the
  reservation id when attributable, else the finding id (`dns-finding=<uuid>`);
  kind `dns-a` or `dns-ptr`; name = the record's owner name; ips = the A
  address or the PTR's address; action created/changed/deleted; before/after
  `{name, type, value, ttl}`; reason = the case from design §6.3; cause
  `dns`, `by: automatic`, `actor: mooring`. A Remove by Dan: `by: manual`,
  actor = his token. `GET /v1/history?cause=dns` is accepted.
- 15d-13: **Channel:** the zone's `primary` address from the applied config,
  port 53 (`MOORING_DNS_PORT` overrides, for tests only), TCP for AXFR, UDP
  with TCP fallback for updates; timeout 10 s; TSIG key and algorithm from
  the zone's `key` in the applied model. The secret never leaves memory.
- 15d-14: **Probe:** `mooring-api dns-probe` (run in the container): AXFR of
  each zone in the applied config; prints zone, server, outcome (ok + record
  count, or the DNS rcode / TSIG error), never record data or the secret. Its
  run on ns10 is a separate go from Dan; it does not hold up the build (C1).
- 15d-15: **Notifications:** the DNS page, the findings list and an SSE event
  `dns` on the existing hub; the generic notification list is 15e.

## 3. Endpoints

`GET /v1/dns` (status), `GET /v1/dns/findings`, `POST
/v1/dns/findings/{id}/remove`, `POST /v1/dns/sweep` (plan, Global
constraints).

## 4. Progress

Plan written; not started.

## 7. Decision log

1. Plan, 2026-12-11, Claude: rulings 15d-1..15 above.
