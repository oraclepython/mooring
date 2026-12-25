# Leg 30: DNS records of stale hosts on DBOS — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved in advance by Dan, 2026-12-25, with the merge and the ns10 upgrade; done 2026-12-25 (PRs #262, #263, ns10 bf7edd8).

**Goal:** when a host goes stale or is seen again, Mooring follows its DNS records to the end, also across a restart, and says what really happened.

**Spec:** design [§4.1](../design/2026-12-24-durable-operations-design.md#41-going-stale-and-active-again); rulings in the [notes](../design/leg-30-dns-records.md). Briefs and ledger: `.superpowers/sdd/leg-30-dns-records/`.

Branch `leg/30-dns-records`, one PR, one ns10 upgrade.

- [ ] **1. Store** (`internal/store`): migration 0024 (`subject`, `finished_at`), the transition with its operation, open jobs by id, the close. Tests: each write refused in turn leaves nothing; a second transition cancels the first; a running operation is not pruned.
- [ ] **2. Followed operations** (`internal/durable`): the workflow save, wait, close. Tests: killed in and after each step; stopped while waiting; the start does not wait for a waiting one.
- [ ] **3. Lifecycle** (`internal/api`, `internal/dnsrec`, `cmd/mooring-api`): the engine uses it, the runner signals, the outcome and its texts. Tests: removed; writes off; refused; a server that comes back; seen again meanwhile; restart while waiting.
- [ ] **4. Close:** review, gate, all end-to-end tests, upgrade test, PR, merge, ns10, checkpoint.

## ns10
- Upgrade per `deploy/README.md` §11 with a data backup (migration 0024): a rollback restores it. dhcpd is not restarted; deletion stays off.
