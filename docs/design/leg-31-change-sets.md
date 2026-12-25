# Leg 31: change sets — notes

Status: [plan](../plans/leg-31-change-sets.md) approved in advance by Dan, 2026-12-25 ("move dns records to dbos, then change sets onto DBOS (N17). Autoapprove plans, open prs, merge and deploy."), done 2026-12-25. Item: N17 (B-203). Design: [`2026-12-24-durable-operations-design.md`](2026-12-24-durable-operations-design.md) §6.2 and §8, slice E.

**Goal:** "make these changes and put them live" is one operation: stage a batch, deploy it, follow its DNS records, and say how it ended, also when Mooring stops in the middle.
**Not in this leg:** deployments and restores on DBOS (slice D, not named by Dan). A deployment that Mooring's stop interrupts is still only marked `interrupted`, as today.

## 1. Findings (main aaff735, from the code)

- `POST /v1/draft/batch` builds its answer and saves it with the revision through `ChangeDesc.Save`, under the pipeline's lock. A change set can use the same code and write its operation in the same transaction.
- `Pipeline.BeginDeploy` returns every refusal before the deployment's row exists; after that the installation no longer depends on the caller's context. The row carries the staged revision's id, so it can be found again.
- At a start `deploy.MarkInterrupted` runs before DBOS starts, so a resumed change set never sees a `running` row of an earlier process.
- The sweeps of the changed zones are queued when a deployment is recorded (`dnsApplied`). Their ids can be read from the queue by zone.
- `operations` needs no new column: no migration.

## 2. Rulings (Claude's calls, under Dan's advance approval)

1. `POST /v1/change-sets` takes a batch's body, `If-Match` and `Idempotency-Key`. Answer: 202, `Location: /v1/operations/{id}`. Refused before anything is stored: draft not empty (409 `draft_not_empty`, checked under the pipeline's lock), a batch that changes nothing (409 `no_change`), no helper (503), a running deployment, and everything a batch is refused for. No dry run: the batch has one.
2. One DBOS workflow `change-set`: **save** (the batch's revision and the operation, one transaction), **run** (outside: deploy, then wait for DNS), **close** (database). Its input is an id only.
3. The operation's `result` holds the state: stage (`staged`, `deploying`, `dns`), the start of the API that began it, the earlier deployments of its revision, actor, revision, deployment, zones, DNS jobs, problems, records left, and the batch's masked answer. The stage is stored **before** the action it names.
4. **Mooring never deploys because it came back up.** A change set found `staged` by a later start of the API becomes `needs_attention`: "staged, not deployed".
5. Found `deploying` by a later start, the deployment's row decides: `applied` → go on with DNS; `failed` or `restored` → `failed`; `interrupted` or `restore_failed` → `needs_attention`, with the row's problems; no row → as `staged`.
6. Within one start: a refused or failed deployment ends the change set as `failed`, unless a person deployed the same revision in between: then that deployment counts (review). The draft keeps the change, as after a refused deployment today.
7. DNS: waits, as leg 30 does, for the jobs of the zones that changed, without polling. Records that are left do not undo anything: the change set is `done`, with the leftovers listed.
8. `needs_attention` ends the workflow. `POST /v1/operations/{id}/resolve` answers it: `deploy` or `discard` for "staged, not deployed", `acknowledge` for an interrupted deployment (Dan looks at the live file and dhcpd himself; the drift page helps). `deploy` starts a new workflow for the same operation. Each checks first that the draft's head is still the staged revision, else 409.
9. If the draft is deployed or discarded by the ordinary means meanwhile, the open question is closed by itself: `done` or `cancelled`, with that reason. Changed after the review: an interrupted deployment is closed only by a later good one or by a person; `acknowledge` compares the live file with the deployment's and says `done` when the change is live; a reconcile that carries the draft over is remembered, so the change does not read as discarded.
10. Notifications: `change-set-failed` and `change-set-attention` (error), `change-set-dns-left` (warning). Success raises none. No history entry of its own: the revision and the deployment write theirs.
11. `GET /v1/operations` (by `kind`, `status`, paged) and `GET /v1/operations/{id}` show batches, DNS records and change sets. Event `operation` with id and status on the stream; no polling in the web.
12. Web: in the Operations menu, no new menu. The batch page gets "Stage and deploy", with a confirmation that dhcpd restarts; it is off while the draft is not empty. A page "Activity" lists the operations, with a page for each. A band shows a change set that needs attention, as drift has.
13. An operation that is `running` or `needs_attention` is never pruned.
14. Inside a database transaction the pipeline's lock is never taken (found in leg 30).
15. `workflowVersion` stays "1": the existing workflows keep their steps.

## 3. Results (2026-12-25)

- Built: followed operations of several kinds (13e5c77), store (54ca77d), the run (e31de4d), list, detail and answers (93eb02b), web (58fd3a6, 88ede67), fixes after the review (c824762). PR #268.
- Found on the way: issue #266, a stop did not wait for a deployment that runs in the background (the web's way). Fixed first, on its own: PR #267. The stop also waits for a deployment that a change set begins after the HTTP server closed.
- The review found no way for Mooring to deploy unasked or twice. It found two important and three minor faults in how a change set ends; four are fixed, one is left ([B-207](../01.legs-backlog/B-207-leg-31-review-minors.md)).
- `Again` takes an operation up under a new workflow id; a number is used up even when its save fails, so the attempt is stored first.
- Checks: 997 API tests, 46 end-to-end tests. The new one kills and stops the API during a deployment against a real dhcpd. Its state "staged, not deployed" is written into the database of the stopped API: that window is too short to hit from outside.
- Upgrade of a copy from bf7edd8: passed; the old version also runs on the new data.
- ns10: about 6 s down, no row lost, dhcpd not restarted. No change set has run on ns10 yet: it would restart dhcpd.
