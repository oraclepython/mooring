# Leg 29: atomic records, and batches on DBOS — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved by Dan 2026-12-24, with the merges and the ns10 upgrades under his standing go of 2026-12-18; in progress.

**29a:** Mooring stopping at a bad moment no longer loses a history entry, a notification or its own staged deletion.
**29b:** DBOS comes into Mooring, and batches are the first to use it: sending a batch again never applies it twice.
**Not in this leg:** DNS removals, deployments and change sets on DBOS (later slices); new pages. Automatic deletion stays off.

Two parts, two PRs, two ns10 upgrades: 29a needs no DBOS and goes live first.

**Spec:** [`2026-12-24-durable-operations-design.md`](../design/2026-12-24-durable-operations-design.md); rulings in the [notes](../design/leg-29-durable-batches.md). Briefs and ledger: `.superpowers/sdd/leg-29-durable-batches/`.

## Tasks

29a, branch `leg/29a-atomic-records`. Tests make SQLite refuse one chosen write, then run the next pass or start. A gap that cannot be reproduced is reported to you, not "fixed".
- [ ] **1. Store** (`internal/store`): the combined transactions for rulings 1 to 6. Tests: refuse each write in turn; nothing of the group remains.
- [ ] **2. Stale and active again** (`lifecycle_engine.go`, `internal/dnsrec`). Tests: after the retry exactly one entry, one notification and one job per zone; the stale brake still holds.
- [ ] **3. Automatic deletion** (`lifecycle_delete.go`, `internal/draft/draft.go`), also host by host. Tests: refused row leaves the draft empty; one notification after a crash, also with deletion off; none after a reset.
- [ ] **4. Deployments and restores** (`internal/draft/deploy.go`), also record-only ones. Tests: refused status leaves the old base; a stop before the history gives a reported gap.
- [ ] **5. Close 29a:** review, gate, all end-to-end tests, PR, merge, ns10.

29b, branch `leg/29b-dbos-batches`, after 29a is live.
- [ ] **6. Database** (`internal/store`): the rename, the `operations` table, and a store that joins a DBOS transaction. Tests: a database from today's version upgrades with its notifications; DBOS's tables and ours fit in one file.
- [ ] **7. DBOS in the API** (new `internal/durable`, `cmd/mooring-api`): start after the migrations and before serving, stop before the store closes, Mooring's logger, a check for work left by another version, clean-up after 30 days. Tests: start, stop, killed and started again, leftover work reported, no secret in any DBOS table or log line.
- [ ] **8. Batches** (`internal/api/batch.go`, `internal/draft`, `openapi.json`): rulings 8 to 13. Tests: killed before and after the save; same key at the same moment twice; same key with another body; refused, then sent again; the draft moved on before the retry; key expired; every existing batch test unchanged.
- [ ] **9. Web:** one key per press of the button, kept for a retry after a lost answer; the page then says the batch is already in. Tests: lost answer, double click, changed batch gets a new key.
- [ ] **10. Close 29b:** measure idle load and batch time with DBOS in a container; review, gate, all end-to-end tests, PR, merge, ns10, checkpoint.

## Review focus
- No transaction stays open during checks, a DNS query, a file write or a dhcpd restart.
- Events reach the web only after the save. Two passes or a repeated start never send a notification twice.
- A batch is never applied twice, and never applied later without you.

## ns10
- Both upgrades: `mooring-api` only; dhcpd is not restarted. Afterwards: healthy, no drift, deletion still off, no new errors in the log.
- **29a** rollback: the previous image. **29b** changes the database: backup first, and a rollback restores that backup, losing what Mooring recorded since.
- 29b adds about 7 MB to `mooring-api` and DBOS's polling, about 480 small statements a minute.
- If task 10 shows that DBOS slows Mooring's own writes noticeably, 29b is not deployed and you decide.
