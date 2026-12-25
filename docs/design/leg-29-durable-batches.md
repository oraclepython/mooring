# Leg 29: atomic records, and batches on DBOS — notes

Status: [plan](../plans/leg-29-durable-batches.md) approved by Dan 2026-12-24 ("Looks good, proceed."), in progress. Item: N17 (B-203). Design: [`2026-12-24-durable-operations-design.md`](2026-12-24-durable-operations-design.md), slices A and D and the DBOS part of B.

**29a:** Mooring stopping at a bad moment no longer loses a history entry, a notification or its own staged deletion.
**29b:** DBOS comes into Mooring, and batches are the first to use it: sending a batch again never applies it twice.
**Not in this leg:** DNS removals, deployments and change sets on DBOS (later slices); new pages. Automatic deletion stays off.

Two parts, two PRs, two ns10 upgrades: 29a needs no DBOS and goes live first.

## 1. Findings (main 046cb27, from the code)

- The gaps G1, G2, G3 and G6 of the design's §2. All four reproduced on the old code by the new tests (#252 to #255).
- A staged row with an empty draft has two meanings today, deployed or reset, and both are logged as "already deployed" (`internal/api/lifecycle_delete.go:57`).
- After a failed pass the engine can wait up to 24 hours (`lifecycle.NextDue`), hence the 10 minutes of ruling 1.
- DBOS v1.11.0 was tried on our schema (design §7.1).

## 2. Rulings (Claude's calls, approved with the plan)

### 29a

1. **Stale / active again (G1):** the mark, history entry, notification and DNS jobs are saved in one transaction. If that fails, nothing is marked and the engine tries again after 10 minutes.
2. If the host's DNS zones cannot be worked out, a full DNS sweep is queued. Today none is.
3. **Staged deletion (G2):** saved in the same transaction as the draft change, so Mooring never takes its own change for yours.
4. **Lost "deleted" notification (G3):** sent at the next pass, saved together with clearing the staged row, even if deletion was turned off meanwhile.
5. Found while planning: if you reset the draft, today's code logs the staged deletion as "already deployed". Mooring will compare revisions, and send no notification after a reset.
6. **Deployments and restores (G6):** the new base and the status `applied` are saved together. A crash after that keeps the deployment restorable, and the start-up check reports missing history.
7. A crash between dhcpd being ready and that save still ends as `interrupted` with drift (G5, a later slice). Old `interrupted` rows are not changed.

### 29b

8. **A batch stays all or nothing.** It is one DBOS workflow with one database step. Its operations are not separate steps, because that would allow half a batch.
9. All checks run first. The step then saves the draft change, the operation and DBOS's record in one transaction.
10. **Crash before that save:** nothing was applied. The operation is closed as cancelled and never applied later by itself. **Crash after it:** the batch is in, and the retry gets the first answer.
11. **`Idempotency-Key`** (optional header). Same key and body: the first answer again, marked as repeated. Same key, other body: 422. A refused batch is not remembered. Keys are kept 24 hours.
12. The web page sends a key by itself. A batch without a key also runs on DBOS, but a retry cannot be recognised. Dry runs do not use DBOS.
13. DBOS gets only ids and the body's SHA-256, never the batch, which can hold a key secret. The saved answer is the masked one.
14. DBOS uses `mooring.db`. Mooring's `notifications` table becomes `mooring_notifications`; nothing changes in the API.
15. The DBOS version is pinned. No Conductor, no account, nothing leaves ns10. If DBOS cannot start, `mooring-api` stops with a clear error, as with a failed migration; dhcpd is not affected.

## 3. Results

### 29a (done 2026-12-25, PR #256, ns10 ef1954e)

- All four gaps failed their tests on the old code and are closed: #252 (G1), #253 (G2), #254 (G3), #255 (G6).
- Checks: every gate step green (920 API tests), 45 of 45 end to end. The review (sonnet) found nothing important. Four of its five minor findings were fixed before the merge: a deletion is announced also when the user deployed it with an edit on top, when the deployment lands during the engine's pass, and when only its history line could not be stored; a notification that could not be stored is tried again after 10 minutes. The rest is B-204.
- When the combined save fails after dhcpd is ready, the answer now names step `adopt` (or `rollback`), and `POST /v1/live/adopt` repairs it. Step `record` now only means that a problem line about the history is missing.
- ns10, 2026-12-25 05:31Z: healthy, no drift, 142 deployments all `applied`, so no old `interrupted` rows; deletion still off; no error in the log; dhcpd not restarted. Data backup `data.bak-2100ade`; no migration.
