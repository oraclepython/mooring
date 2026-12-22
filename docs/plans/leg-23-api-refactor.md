# Leg 23: API refactor — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** 23a done 2026-12-22 (PRs #155, #156, #157; on ns10 at f26362f). 23b and 23c approved by Dan 2026-12-22 ("approved, merge, deploy"), building.

**Goal:** Stage and the batch test agree; the API package is easier to change; its tests no longer hide a route that would accept a name.
Notes and decisions: [`leg-23-api-refactor.md`](../design/leg-23-api-refactor.md).

Briefs and ledger: `.superpowers/sdd/leg-23-api-refactor/`. Every task: focused tests by the implementer, full diff read by the
controller. Every part: whole gate, one sonnet review, full e2e, then PR.

## 23a: bugs (ships alone)

- [x] **Task 1** (`internal/api`): #152, #153, #154, three stacked branches and PRs, each test seen red first.

## 23b: structure, branch `leg/23-api-refactor` (ships once, no behaviour change)

- [ ] **Task 2** (`cmd`, new `internal/unixsock`): one `Listen`; test moved (decision 3).
- [ ] **Task 3** (`internal/api`): `decodeBatch`, `planBatch` on operations; the names test (decisions 4, 5).
- [ ] **Task 4** (`internal/api`): split `blocks.go` by moving only (decision 6). After task 3.

## 23c: tests, branch `leg/23c-test-ids` (nothing to deploy)

- [ ] **Task 5**: the shrinking list; reservations, subnets, pools, views, profile, structured (about 125 lines).
- [ ] **Task 6**: classes, groups, shared networks, peers, option definitions, keys (about 160 lines).
- [ ] **Task 7**: comments, batch, blocks and the single leftovers (about 70 lines); then delete the translation, `byID` and the list.

Tasks 5 to 7 change the same helpers, so they run one after the other. Check for each: the same tests run, no assertion changed, and in
three places a name put back by hand makes the test fail.

## Risks

- 23b touches the batch path of every web change: the full e2e and the names test cover it. Rollback is the old image; no migration.
- 23c is large and dull: a mistake would weaken a test. Hence the unchanged assertions and the strict lookup.
