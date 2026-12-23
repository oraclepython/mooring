# Leg 24: conf and semantics edges — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** done 2026-12-22 (PRs #173 to #177, ns10 76e8e5c).

**Goal:** the DNS warnings and the "restart needed" state are right at the edges listed in N7.
Notes and decisions: [`leg-24-conf-edges.md`](../design/leg-24-conf-edges.md).

Briefs and ledger: `.superpowers/sdd/leg-24-conf-edges/`, written after approval. Every task: the test first and seen red, full diff read by the
controller, gate. Tasks 1 to 4 are bugs: one GitHub issue, one `fix/` branch from the latest main and one PR each.

- [x] **Task 1** (B-130, `internal/api/reservations.go`): `followRename` ignores case. Tests: `Host2`/`host2` renamed `other` gives `other`;
  `Host1`/`Host1` renamed `host1` gives `host1`; `custom` stays.
- [x] **Task 2** (B-127, `internal/conf/semantic/ddnsnames.go`): closed literal gates before computed ones. Tests: both mixes give no finding;
  computed with the other gate open still warns; `DNSDesired` then says "DDNS off".
- [x] **Task 3** (B-128, B-126, `internal/profile/ns10/checks.go`, `internal/conf/semantic/places.go`): decisions 3 to 5. Tests: a name from global,
  group and the pool's subnet each silence the pool check, a name in a sibling subnet does not; a shared network inside a named and an unnamed
  group keeps its finding id; hosts with each gate off, on and computed. The one test that expects the false warning is changed on purpose. The
  ns10 acceptance counts must not change.
- [x] **Task 4** (B-123, `internal/api/dhcpdload.go`, `dhcpevents.go`, `internal/store/dhcpevents.go`, `cmd/mooring-api`): decision 6. Tests: chmod
  and identical rewrite after the start stay `loaded`; an edit is `stale`; edited and put back is `loaded`; a file changed before the hash was
  taken stores none and stays `stale`; the hash survives an API restart; a new `dhcpd-started` does not reuse the old hash.
- [x] **Task 5** (B-129, B-131, branch `leg/24-ddns-hostname-codes`; `internal/api`, OpenAPI, `schema.d.ts`): `set_by_expression`, and the tests for 409
  `exists`, text with expression, a number and an array. After task 1 (same test file).
- [x] **Close-out:** one sonnet review over the five diffs, full e2e, one deploy to ns10 (no migration, compose unchanged), checkpoint. On ns10
  compare the draft's warnings before and after: only false ones may go.

## Risks

- Task 4 could hide a restart that is needed. Hence the ctime guard around the hash, and `stale` whenever there is no hash.
- Task 3 removes warnings. The ns10 acceptance test and the comparison on ns10 cover it.
- Rollback is the old image.
