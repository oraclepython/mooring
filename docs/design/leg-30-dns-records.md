# Leg 30: DNS records of stale hosts on DBOS — notes

Status: [plan](../plans/leg-30-dns-records.md) approved in advance by Dan, 2026-12-25 ("Autoapprove plans, open prs, merge and deploy"); done, on ns10 since 2026-12-25 (bf7edd8). Item: N17 (B-203). Design: [`2026-12-24-durable-operations-design.md`](2026-12-24-durable-operations-design.md) §4.1, slice C.

**Goal:** when a host goes stale or is seen again, Mooring follows its DNS records to the end, also across a restart, and says what really happened.
**Not in this leg:** automatic deletion (stays off), deployments on DBOS (slice D), change sets (slice E, leg 31).

## 1. Findings (main 68e144f, from the code; the DBOS ones tried)

- The mark, history, notification and DNS jobs are saved together since leg 29a. But the texts say "DNS records removed" at that moment, before the DNS server was asked. With DNS writes off, or a server that refuses, that is never true and nobody is told.
- The DNS job queue is sound: a job's row is deleted only when a run that began after its last trigger ended well (`Rev`). So "this job's id is gone" means "the zone was checked after the mark".
- DBOS v1.11.0, tried with a throwaway program: a workflow whose step waits stays `PENDING` through a clean stop and through a kill, and the next start goes on with that step. The interrupted step is not recorded as failed, and the finished first step does not run again.

## 2. Rulings (Claude's calls, under Dan's advance approval)

1. A transition is one DBOS workflow `host-dns` with three steps: **save** (database), **wait** (outside), **close** (database). Its input is the operation's id only.
2. **save** writes what it writes today plus an operation `dns-records`, status `running`, with the ids of its DNS jobs. A crash before it: nothing happened, and the engine's next pass does it again.
3. **wait** ends when none of those jobs is left. It reads the jobs first, then waits for the runner's signal. No polling. A failing job keeps its own retries, so an operation can stay `running` for as long as a DNS server is down.
4. **close** writes the outcome: one history entry, and a warning notification `host-dns-left` only when records are left. All in one transaction, and only while the operation is still `running`.
5. **What is left.** Stale: the records Mooring still owns for the host. Active again: the host's open findings `would_write`, `update_refused`, `changed_meanwhile` about records the applied configuration wants for it at that moment (changed after the review: a refused removal of an old record is not a missing one). If it wants none, because a deployment removed the host or its zones, the outcome is "DNS records not restored: the applied configuration has none for this host", without a notification. The text names at most three, with the reason.
6. The host changes state again meanwhile: the new transition cancels the running operation in the same transaction. The DNS runner works from the present state, so nothing has to be undone.
7. The texts at the mark become "DNS records are being removed / restored". A host without DNS records gets no operation and no word about DNS.
8. The DNS job queue itself stays as it is, and so do the sweeps after a deployment: a start queues a full sweep, which heals a lost one.
9. A `running` operation is never pruned. DBOS's limit of recovery attempts is lifted for this workflow: a long DNS outage with many restarts must not end it in silence.
10. `workflowVersion` stays "1": the steps of the existing workflow do not change.

## 3. Results (2026-12-25)

- Built: store and migration 0024 (517ba6a), followed operations on DBOS (ece9717, c4d22b8), the lifecycle engine and the outcome (6b5d338, 6c2bd4b). PR #262; the fix of issue #261 is PR #263.
- The review found one important defect, a false "DNS records restored" when a deployment removed the host meanwhile, and three minor ones. All are fixed.
- Inside a database transaction the pipeline's lock is never taken: draft writes hold it while they wait for the database's write lock. The applied model is read straight from the store there.
- When DBOS cannot record the end of the waiting, the operation is closed all the same, and its step number stays the same in a replay.
- Checks: 954 API tests, 45 of 45 end-to-end tests, the upgrade of a copy from 649d75a.
- ns10: about 6 s down, no row lost, dhcpd not restarted. No host has changed state on ns10 since, so the first real outcome entry is still to be seen.
- Left over: [B-206](../01.legs-backlog/B-206-leg-30-review-minors.md).
