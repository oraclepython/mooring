# Leg 33: DBOS status view — notes

Status: [plan](../plans/leg-33-dbos-status.md) approved by Dan, 2026-12-25. Item: N18 ([B-208](../01.legs-backlog/B-208-dbos-status-view.md)).

**Goal:** answer "is anything still running or left over in DBOS?" without opening the database.
**Not in this leg:** buttons to repair, cancel or delete workflows; the DBOS Console and Conductor.

## 1. Findings (main a768b3a, from the code)

- `durable.Runner.settle` already lists the open workflows at the start, and only logs those of another version or of a kind nobody follows.
- A batch whose save is refused leaves a workflow with status `ERROR` and no operation. That is normal, so `ERROR` alone is no problem.
- An operation that needs attention has no open workflow: the workflow ended when the question was asked.
- `Again` takes an operation up as workflow `<id>.<n>`.
- DBOS marks a workflow's end just after Mooring's transaction with the operation's end.
- `operations` and DBOS's tables share `mooring.db`, but the two lists are read one after the other.

## 2. Rulings (Claude's calls, approved with the plan, unless marked)

1. Read-only. `GET /v1/engine`: what is open, and what does not fit Mooring's operations. Nothing resumes, cancels or deletes.
2. Read through DBOS's public `ListWorkflows`, without inputs, outputs or error texts; no SQL on DBOS's tables.
3. Open is `PENDING`, `ENQUEUED`, `DELAYED`, `SUSPENDED` and `MAX_RECOVERY_ATTEMPTS_EXCEEDED`. Ended workflows are not listed: one that ended while its operation still runs is found from the operation.
4. Problems, one per workflow or operation, the first that fits: `other_version`, `not_followed_kind`, `suspended`, `recovery_used_up`, `operation_gone`, `operation_ended`; for an operation that runs with no open workflow, `no_workflow`.
5. The last three count only after 1 minute: from the operation's end, from the workflow's or operation's start, and in each case from Mooring's own start, because recovery takes a moment.
6. The two lists are not read at one moment, so a problem counts only when a second comparison right after finds it too.
7. An open workflow whose operation needs attention is no problem by itself; the first four problems of ruling 4 count for it too (review). One whose operation has just ended, or asks, is not listed as open either: Mooring tells of the end moments before DBOS marks it, and a page that reads at that event would go on showing "1 open". (Found in the check of task 2.)
8. If DBOS cannot be read the answer is 503 `engine_unavailable`, and the page says so. It never says "nothing left over" then.
9. One check 2 minutes after the start raises a notification `engine-leftovers` (warning) when there are problems, but not again for the same ones as last time. One timer, no polling. (Dan's decision 1: taken as recommended.)
10. Web: a panel at the top of Operations > Activity, no new menu. It reads again on the operation events that the list already uses.
11. No migration, no new setting.

## 3. Results (2026-12-25)

- Built: `Runner.Open`, the comparison, `GET /v1/engine` and the check after the start (8a4df1e), the panel (4f74931), the end-to-end test (4450aaf), fixes after the checks and the review (45eac61, 9bf9f3c). PR #275, merged as b9cad95.
- Found in the check of the panel: the failure text was only "Service Unavailable"; finished work could go on showing as "1 open", because DBOS marks the end just after Mooring tells of it.
- The review found no serious defect and no false alarm, and confirmed that the view only reads. Fixed: steady events could keep the panel empty; a question hid real DBOS problems of its operation. The rest is in [B-210](../01.legs-backlog/B-210-leg-33-review-minors.md).
- Checks on 9bf9f3c: the full gate (1029 API tests) and all 52 end-to-end tests.
- Upgrade of a copy from d742006: passed; the old version also runs on the new data.
- ns10: about 7 s down, no row lost, dhcpd not restarted, no drift. The view shows nothing open and nothing left over.
