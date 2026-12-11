# Leg 15d: DNS reconciliation — notes

Status: merged 2026-12-11 (PR #50, main 32f370e) and deployed to ns10 with DNS writes off (Dan: "open pr, merge and deploy").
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

Built 2026-12-11; see §5. SDD ledger (scratch) deleted after the checkpoint.

## 5. Results

All on `leg/15d-dns-reconciliation`, every task reviewed by a sonnet seat; gate
green, `go test -race` on the DNS packages, e2e `TestDNSEndToEnd` and
`TestDNSEndToEndWritesOff` green.

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1 | `internal/dnsclient`: AXFR, query, conditional UPDATE, TSIG (own `TsigProvider`: miekg/dns 1.1.74 dropped hmac-md5) | 2ddcb50, 85b2c71 | 1 fix round: TCP retry unsigned; unsigned NOERROR refused |
| 2 | `semantic.DNSDesired`, `DNSZones`, shared `hostDDNS` with `DDNSZones` | cc93151 | clean |
| 3 | `dnsrec.Plan` (pure) | d147890, 1c71834 | 1 fix round: reserved address never dynamic |
| 4 | `dnstest` fake server, `dnsrec.ZoneKey`, `mooring-api dns-probe`, README §8c | 733908f | clean |
| 5 | Store: `dns_jobs`, `dns_findings`, `dns_owned`, migration 0013 | b1de337 | clean |
| 6a | Runner core: stored queue, gate, back-off, sweep, writes on/off, findings, history, owned set | a50c019, c0498b3 | 1 fix round: hot loop on store error; bookkeeping survives shutdown |
| 6b | Prereq retry, per-name and unconditional modes, host and remove jobs | ab1d73f | clean |
| 7 | Triggers (applied deployment, dhcpack/ddns events, lease end, start, daily) and wiring; env | 99bb760 | clean |
| 8 | `/v1/dns`, findings, remove, sweep; history `cause=dns`; OpenAPI; compose; README §1/§11 | 90f0e97 | clean |
| 9a | Web DNS page, sidebar, SSE `dns` | a9802ea, ccfff60 | 1 fix round: status stale guard, separate errors, filter source |
| 9b | e2e: rename/re-IP, unattributed kept, writes off = zero UPDATEs | ad82a1d | clean |
| Final | Whole-RRset prerequisites; dyn-only removal, Reserved = every fixed address; no lease data → no dyn removal; mass-removal guard; network errors retry; job `rev` (trigger during a run kept); probe command; dnstest race | ec99c33, e45026e, c9f5fc4 | re-review: all addressed |

Dispatches: sonnet 26, opus 0. Fix rounds: T1 1, T3 1, T6a 1, T9a 1, final
wave 1, others 0. Sonnet never fell short twice on a task.

### Deployment (2026-12-11)

ns10 upgraded 8d32463 → 32f370e by README §11 "Upgrade to leg 15d" (Dan's
go). Images api `sha256:a81a65ae…8324`, helper `sha256:f36d56b2…3b79`,
leases `sha256:ebc9aff0…cff38`, equal on ns10. Backups `data.bak-8d32463`,
`compose.yml.8d32463`, `.env.8d32463` (migration 0013: rollback needs the
data backup). Three containers healthy, no WARN/ERROR, drift false, last
deployment applied with no problems. `MOORING_DNS_WRITES` unset (off).

- `dns-probe`: AXFR **REFUSED** on all five zones (`10/30/40.168.192.in-addr.arpa.`,
  `wifi.homelab.org.`, `wired.homelab.org.`) → the runner works per name
  (`transfer_refused` ×5); unattributed records cannot be seen until
  Technitium allows zone transfer for `rndc-key`.
- Start sweep: 43 `would_write` — 42 missing (17 A wifi, 3 A wired, 18 PTR
  40.168.192, 4 PTR 30.168.192) and 1 overwrite (`xboxswired.wired` A .25 →
  .5); 0 untracked. Spot-checked with `dig` against ns10: matches.
- Next (Dan): allow AXFR in Technitium; B-155 one supervised real add +
  delete; then `MOORING_DNS_WRITES=on`.

### Writes on, Technitium enabled (2026-12-11)

Dan set `MOORING_DNS_WRITES=on` (seen on by 14:06Z). Every update was then
refused; found and fixed step by step (Technitium changes by Dan, reads via
its API with a read-only session token in `~/.technitium-token`):

1. **Key per zone.** `30.168.192.in-addr.arpa.`, `wifi.homelab.org.` and
   `10.168.192.in-addr.arpa` still used `rndc-key`; they were switched to
   `mooring-key` in Mooring and deployed (two revisions, 14:30Z). All zones now use
   `mooring-key`.
2. **Source address.** Technitium's log: "request IP address is not
   allowed by the zone". Mooring's API container sends from its Docker
   bridge address **172.20.0.2**, not 192.168.10.10. Dan added
   `172.20.0.0/16` to each zone's Dynamic Updates network list.
3. **Security policy.** Log: "refused … due to Dynamic Updates Security
   Policy". The policy for `mooring-key` named only the zone itself
   (`wired.homelab.org`); Technitium matches that name exactly. Dan added
   `*.<zone>` entries.
4. **Zone transfer.** "Allow only zone name servers" refused AXFR from
   172.20.0.2; Dan allowed the address with `mooring-key`. The four zones
   now sweep in `transfer` mode.

How to tell Technitium's answers apart (tested with no-op prerequisite-only
updates): wrong secret or unknown key → **NOTAUTH** (Mooring reports a TSIG
error); unsigned, or a signed request refused by zone policy → **REFUSED**
(Mooring reports `update_refused`). REFUSED with a good key = zone ACL or
policy; read Technitium's log for the reason.

Result (sweep 15:38:58Z): all 4 wired A + 4 PTR (30.168.192) and 17 wifi A
+ 18 PTR (40.168.192) written, incl. the overwrite `xboxswired` .25 → .5
(the whole-RRset prerequisite on a real server): **B-155 done**. dhcpd's own
DDNS: 0 failures. Dan then removed the zone `10.168.192.in-addr.arpa` from
the config (not needed for reservations or dynamic leasing; deployed 15:43Z).

AXFR exposed 27 `unattributed` findings, of which 12 were glue
(`ns.homelab.org. A`) and DNS-SD printer PTRs offered for removal, and the
removed zone's `transfer_refused` finding stayed open forever. Issues
**#52** (removed zone keeps status row and open findings) and **#53**
(non-host records reported and removable) fixed on `fix/52-…`/`fix/53-…`
(PR #54, #55; sonnet implementers, controller gate green), merged
(`main` f61f08f) and deployed: ns10 32f370e → f61f08f at 16:29Z by README
§11 (Dan's go; images api `3faf306e…`, helper `64978e6d…`, leases
`d406c0d0…`, equal on ns10; backups `data.bak-32f370e`,
`compose.yml.32f370e`, `.env.32f370e`; no migration). Healthy, no
WARN/ERROR, drift false. First sweep: the 10.168 finding and all 12
glue/DNS-SD findings resolved. 15 `unattributed` host leftovers remain for
Dan (B-156).

## 6. Notes for later legs

- Writes are **on** on ns10 and work against Technitium (§5 above). A new
  zone needs, in Technitium: `mooring-key` allowed, Dynamic Updates from
  `172.20.0.0/16`, a security-policy entry for `*.<zone>` (not only the
  zone name), and zone transfer for the same address and key (README §8c).
- Mooring manages host records only (#53): records outside the zone, at the
  apex or with a `_` label give no finding and cannot be removed.
- A full sweep forgets zones removed from the config (#52).
- 15e takes the grace (60 min fixed here) and sweep hours into the
  lifecycle settings, and stale/deleted reservations into DNS removals.
- Open minors: backlog B-152..B-154, B-156, B-157.

## 7. Decision log

1. Plan, 2026-12-11, Claude: rulings 15d-1..15 above.
2. Plan approval, 2026-12-10, Dan: "approve 15d implement it".
3. Build, 2026-12-10, Claude: TTL of a Mooring write = literal `ddns-ttl`, else min(`default-lease-time`/2, 3600), else 3600 (dhcpd 4.4.3-P1 `server/ddns.c:397-421`, `includes/dhcpd.h:865-869`).
4. Build, Claude: `ddns-hostname` unset or computed → untracked `computed at run time`.
5. Build, Claude: `ErrUnsupported` (NOTIMP/FORMERR) enters 15d-9's unconditional mode.
6. Build, Claude: at a desired name+type, wrong values pair with missing ones as overwrites; extra values are removed (D6 "and only that"), owned or not.
7. Build, Claude: applied model = revision `Draft().BaseID` (what drift compares with).
8. Build, Claude: ids `dns-job=<uuid>`, `dns-finding=<uuid>`; jobs carry `actor` (manual Remove → `by: manual`).
9. Build, Claude: a `dynamic` job runs a full sweep; leases = current + 7 days of history.
10. Build, Claude: owned set = desired ∪ owned records still observed whose removal did not happen.
11. Build, Claude: zone status adds `updates: conditional|unconditional`.
12. Build, Claude: no events socket → gate nil → DNS jobs wait, WARN at start.
13. Build, Claude: findings paging exactly as `/v1/dhcp-events` (limit 1..1000; the plan's "1..500" was a slip).
14. Build, Claude: unsigned NOERROR answers are refused (`ErrTSIG`).
15. Build, Claude: bookkeeping after a DNS call uses a non-cancellable 10 s context.
16. Final review, Claude: prerequisites computed from the runner's current view of the full RRset (supersedes the planner-carried `Present`, entry 6's mechanics).
17. Final review, Claude: dynamic-leftover removal only for records named `dyn-<a-b-c-d>` of their address; Reserved = every fixed address (tracked or not). Supersedes the earlier "any lease address is dynamic".
18. Final review, Claude: a `dyn-` record with no lease row is removed only when lease data exists; with none it is reported. Supersedes "no lease at all → removed".
19. Final review, Claude: mass-removal guard — zero desired records in total → removals become `would_remove` + WARN.
20. Final review, Claude: a network error on UPDATE fails the job (back-off) instead of a finding.
21. Final review, Claude: job `rev`; `DNSJobDone(id, rev)` re-queues when a trigger merged meanwhile.
22. Merge and deploy, 2026-12-11, Dan: "when done with the entire leg of work, open pr, merge and deploy" (writes stay off).
23. ns10, 2026-12-11, Dan: `MOORING_DNS_WRITES=on`; every zone uses `mooring-key`; Technitium allows updates and AXFR from the Mooring container's network (`172.20.0.0/16`) with policy `*.<zone>`. Supersedes "writes ship off" and the B-155 precondition (done by the live sweep).
24. ns10, 2026-12-11, Dan: zone `10.168.192.in-addr.arpa` removed from the config: not needed for any Mooring operation, reservations or dynamic leasing.
25. Fix #52, 2026-12-11, Claude: a full sweep resolves open findings of zones not in the applied model and drops their status rows, even when another zone failed; a targeted sweep does not.
26. Fix #53, 2026-12-11, Claude: Mooring manages host records only — observed records outside the zone (glue), at the apex or with a `_` label (DNS-SD/SRV) give no action and no finding; Remove refuses them in the API and the runner. Refines 15d-3 and entry 6.
27. Fixes, 2026-12-11, Dan: "push merge deploy" — PR #54, #55 merged, ns10 → f61f08f.
