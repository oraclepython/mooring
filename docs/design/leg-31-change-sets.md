# Leg 31: change sets — notes

Status: [plan](../plans/leg-31-change-sets.md) approved in advance by Dan, 2026-12-25 ("move dns records to dbos, then change sets onto DBOS (N17). Autoapprove plans, open prs, merge and deploy."), in progress. Item: N17 (B-203). Design: [`2026-12-24-durable-operations-design.md`](2026-12-24-durable-operations-design.md) §6.2 and §8, slice E.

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
3. The operation's `result` holds the state: stage (`staged`, `deploying`, `dns`), the start of the API that began it, actor, revision, deployment, zones, DNS jobs, problems, records left, and the batch's masked answer. The stage is stored **before** the action it names.
4. **Mooring never deploys because it came back up.** A change set found `staged` by a later start of the API becomes `needs_attention`: "staged, not deployed".
5. Found `deploying` by a later start, the deployment's row decides: `applied` → go on with DNS; `failed` or `restored` → `failed`; `interrupted` or `restore_failed` → `needs_attention`, with the row's problems; no row → as `staged`.
6. Within one start: a refused or failed deployment ends the change set as `failed`. The draft keeps the change, as after a refused deployment today.
7. DNS: waits, as leg 30 does, for the jobs of the zones that changed, without polling. Records that are left do not undo anything: the change set is `done`, with the leftovers listed.
8. `needs_attention` ends the workflow. `POST /v1/operations/{id}/resolve` answers it: `deploy` or `discard` for "staged, not deployed", `acknowledge` for an interrupted deployment (Dan looks at the live file and dhcpd himself; the drift page helps). `deploy` starts a new workflow for the same operation. Each checks first that the draft's head is still the staged revision, else 409.
9. If the draft is deployed or discarded by the ordinary means meanwhile, the open question is closed by itself: `done` or `cancelled`, with that reason.
10. Notifications: `change-set-failed` and `change-set-attention` (error), `change-set-dns-left` (warning). Success raises none. No history entry of its own: the revision and the deployment write theirs.
11. `GET /v1/operations` (by `kind`, `status`, paged) and `GET /v1/operations/{id}` show batches, DNS records and change sets. Event `operation` with id and status on the stream; no polling in the web.
12. Web: in the Operations menu, no new menu. The batch page gets "Stage and deploy", with a confirmation that dhcpd restarts; it is off while the draft is not empty. A page "Activity" lists the operations, with a page for each. A band shows a change set that needs attention, as drift has.
13. An operation that is `running` or `needs_attention` is never pruned.
14. Inside a database transaction the pipeline's lock is never taken (found in leg 30).
15. `workflowVersion` stays "1": the existing workflows keep their steps.
