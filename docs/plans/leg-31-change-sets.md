# Leg 31: change sets — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved in advance by Dan, 2026-12-25, with the merge and the ns10 upgrade; done 2026-12-25 (PRs #267, #268, ns10 b4afd30).

**Goal:** "make these changes and put them live" is one operation that survives a stop of Mooring and says how it ended.

**Spec:** design [§6.2, §8](../design/2026-12-24-durable-operations-design.md#62-change-set-batch-deploy-follow-up); rulings in the [notes](../design/leg-31-change-sets.md). Briefs and ledger: `.superpowers/sdd/leg-31-change-sets/`.

Branch `leg/31-change-sets`, one PR, one ns10 upgrade.

| # | Task | Contents | Tests |
| --- | --- | --- | --- |
| 1 | `internal/durable` | a `Follow` per kind of operation; a followed operation can be taken up again under a second workflow id; `host-dns` keeps its name and steps | leg 30's tests unchanged; both kinds side by side; an operation taken up twice; killed at each step |
| 2 | `internal/store` | conditional update of an operation's status and state, in and outside a transaction; paged list by kind and status; pruning spares `needs_attention`; jobs by zone; records left among given ones | each condition; paging; nothing pruned that is open |
| 3 | `internal/api`: run a change set | `POST /v1/change-sets`, the run and its stages, close, notifications; wiring in `cmd/mooring-api` | each refusal; success; deployment refused and failed; draft changed meanwhile; stopped at each stage and started again; no deployment by itself after a start; same key twice |
| 4 | `internal/api`: see and answer it | `GET /v1/operations`, `/{id}`, `resolve`, closing by itself (ruling 9), OpenAPI, `docs/uri-reference.md` | each action, each 409; deployed or discarded by hand; no secrets in answers |
| 5 | `web` | "Stage and deploy", "Activity" list and page, band | component tests; browser test |
| 6 | Whole | review of the branch, e2e against a real dhcpd including an API killed during a change set, all e2e, PR, merge, ns10 upgrade, records | upgrade test bf7edd8 → new |

Tasks 1 and 2 run at the same time, then 3, 4, and 5 on their API.

**Deploy:** no migration; `compose.yml` unchanged; data backup as always; dhcpd is not restarted by the upgrade. On ns10 no change set is run as a test: it would restart dhcpd.
