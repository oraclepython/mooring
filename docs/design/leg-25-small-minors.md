# Leg 25: small API, model and ops minors — notes

Status: **done 2026-12-23**, on ns10 at a045093. Plan approved by Dan 2026-12-23 ([plan](../plans/leg-25-small-minors.md)). Dan, 2026-12-23: "go ahead" to writing these notes and the plan,
to moving B-181 out of N9 and to closing B-088, B-089 and B-165.
Item: N9 (26 backlog entries; 22 left after those four).

## 1. Scope

The leftovers of earlier reviews: what is really wrong gets fixed, the rest is closed with its reason. Out of scope: B-181 (its own group, N13),
any change to the rendered file, ns10's configuration, a store migration.

## 2. Findings (main d5393c3, read in the code 2026-12-23)

| Item | What is true today |
| --- | --- |
| B-190 (#172) | Confirmed. `helperproto.Call` returns on the failed write and never reads the refusal. Tried with a throwaway program: after the failed write the answer was still readable, 200 of 200. |
| B-185, branch | Confirmed by reading. `placeInBranch` finds `elsif/N` and `cases/N` by position when the step runs; the web guards only its own Blocks tab. |
| B-178, buffer | **Already fixed** by a35e94e (leg 21d): `lossyLimit` keeps 64 places for normal events, with a test. |
| B-178, panic | Confirmed. When `run.Wait` panics, the result says `failed` from the row as it was at the start; the store may say `interrupted`. |
| B-152, host jobs | **Not a bug.** The mass-removal guard acts when the applied config yields no DNS records at all. A host job without desired records returns before it plans, so it cannot remove anything in that state. |
| B-152, zone error | Confirmed. A store error in `sweepZone` returns without `setZone`, so the DNS page shows the previous check and no error. The job is retried and logged. |
| B-152, history | Confirmed. When the history write and then the finding's update fail, the second error is discarded. |
| B-152, NOTAUTH | Harmless. The runner falls back to queries per name, and those report a bad key as a TSIG error. |
| B-077 | Confirmed. Only `SessionCheck` deletes an expired session. |
| B-114 | Confirmed: never pruned; record and resolve are two statements. |
| B-104 | Half true. A deployment, restore or reconcile recomputes the lease subnets, so a truncated snapshot costs nothing. Adopt and import do not recompute. |
| B-105 | The stored `pruned` is always 0. The `ia_*` spellings are DHCPv6 leases, which Mooring does not manage. |
| B-164 | Confirmed: a read-now answer with `error` is logged at Info. |
| B-093 | Confirmed for reservations, keys, classes and failover peers. The summary is made before the model is read. |
| B-098 | `Effect.kind` has no enum. The `omapi-key` subject and `anchor_label` show an id. |
| B-173 | What is left: a global item's "last change" can be wrong when an equal item before it was added or removed, and looks back 1000 entries; the scope index is rebuilt per target; verbatim words are shown. Key secrets are not verbatim items. |
| B-184, label | Confirmed: `ZoneForm` shows the bare id once the queued key is gone. |
| B-192, rename | **Gone.** A rename no longer touches the DNS hostname (res-1, #198). |
| B-193, B-194, B-177, B-188 | As their entries say. |

## 3. Decisions (Claude's calls, open to Dan's correction)

1. **B-190:** the fix is in `Call`: after a failed write it still tries to read the answer, and returns the write error only if there is none. The
   helper does not change: it goes on refusing a foreign peer before it reads anything from it.
2. **B-185, branch:** `POST /v1/blocks/{id}/blocks` takes an optional `branch_text`: the `expr_text` or `value_text` of the branch as the client read
   it. If the branch at that position has another text when the step runs, the answer is 409 `branch_changed`. The check is in the edit, so it holds
   for a single write, a dry run and any order of batch steps. The web always sends it for a branch of a block that is in the draft. Limit: a branch
   of a block that is itself still in the batch has no text from the API; there the form's own checks stay the only guard.
3. **B-178:** after a panic the row is read back from the store for the result; if that fails, `failed` as today.
4. **B-152:** a failed zone check always sets the zone's status and error; the discarded error is logged. The other points are closed, see 9.
5. **B-077:** expired sessions are deleted at start and at the audit's sweep tick (no new timer), whatever `audit_retention_days` is.
6. **B-114:** drift events older than `audit_retention_days` are deleted at the same tick (0 keeps them); the newest one always stays, because it is
   the current state. Record and resolve become one transaction.
7. **B-104, B-105, B-164:** adopt and both imports recompute the lease subnets. The stored counts leave `pruned` out (the write's own answer keeps
   it). A read-now answer with an error is a Warn, once per failure streak.
8. **B-193:** `moor.sh` asks for `--go` on the DNS sweep, the removal of a DNS record, and both settings PATCHes, but not with `dry_run=true` or `1`.
   `SKILL.md` lists the routes that act at once, including watches and notifications, which stay ungated.
9. **Closed without code:**

| Item | Why |
| --- | --- |
| B-088, B-089, B-165 | Dan, 2026-12-23: a test seam, an unreachable panic, one harmless extra read |
| B-096 | A lone create is always refused, so a lone 201 cannot happen; the batch tests cover the rest |
| B-099 | Two runs draw two ids; a client that wants the same one sends it. One sentence in the OpenAPI text says so |
| B-163 | The safety-net read (300 s by default) and the L-stale finding cover a lost nudge |
| B-173, rest | A label at an edge, no measured slowness, and no secret shown |
| B-152, rest | Harmless (section 2), or cases that cannot arise or repair themselves at the next sweep; an unsigned transfer can only cause a change that the server itself then checks against a signed prerequisite |
| B-184, step | The error already stands in the row of the step that caused it |
| B-192, rest | Accepted: a very short window at dhcpd's start, and a wait of at most 3 s per start event |
| B-098, labels | The id is right and leads to the entity; only the enum is added |

10. **B-185, form:** equal buttons get the block's position in their accessible names; removing a branch moves the focus to the next one, else to the
    add button; a refusal that comes back after the lines were moved is shown above the form, not at a line.
11. **B-183** is limited to the three lists people look at: lease history, notifications and DDNS. The rest is closed.

## 4. Progress

See the [plan](../plans/leg-25-small-minors.md).

## 5. Results

| Task | Built | PR |
| --- | --- | --- |
| 1 (B-190, #172) | `Call` reads the answer after a failed write; `TestPeerCredChecked` failed 435 of 3000 runs before, 0 after | #215 |
| 2, 3 (B-185, #211) | `branch_text` and 409 `branch_changed`; the web sends it on Apply, in a batch and in a step edit | #216 |
| 4 (B-178, #212) | the result of a deployment that panicked carries the stored status | #217 |
| 5 (B-152, #213) | every failed zone check shows in the zone's status | #218 |
| 6, 7 (B-077, B-114, B-104, B-105, B-164) | `SessionPrune`, `DriftPrune`, record and resolve in one transaction; lease subnets after adopt and import, no stored `pruned`, one Warn per streak | #219 |
| 8 to 11 (B-093, B-098, B-099, B-194, B-184, B-185, B-193, B-177, B-188, B-183, B-192) | no "rename a to a", effect kinds and id wording, form details, the `moor.sh` gate, tests | #220 |

One review of the joined branches: no Critical or Important finding, 4 Minor (B-196), no fix round; one fix round in task 10 (odd paths). Gate (848 API
tests) and full e2e green on the joined code. Task 7's agent was stopped by Dan and the task finished by the controller. Dispatches: sonnet 12, opus 0.

ns10 after the deploy: healthy, drift false, gate open, no WARN or ERROR, dhcpd not restarted, 0 warnings, 1 lease and no zone error before and after; 28 expired
sessions deleted at the first start, no drift event old enough. Images by ID equal; backup `data.bak-7beab64`, `.env.7beab64`.

## 6. Notes for later legs

- A stored draft change keeps its `branch_text`, so its replay onto a hand-edited live file is refused when that branch's condition was edited.
- `moor.sh` gates every write with a `%` in its path, since the server decodes it and the gate does not.
- `counts.pruned` is right only in the answer of `PUT /v1/leases` and of a read-now; stored syncs before this leg still hold a 0.

## 7. Decision log

1. Start, 2026-12-23, Dan: "go ahead" (notes, plan, B-181 out of N9, B-088, B-089 and B-165 closed).
2. Plan, 2026-12-23, Dan: "approved. Build, open prs, merge and deploy."
3. Task 7, 2026-12-23, Dan: "finish it", after its agent had been stopped.
4. Task 10, 2026-12-23, Claude: `moor.sh` sends paths as written and gates any write with an encoded path; this extends decision 8.
5. Task 8, 2026-12-23, Claude: the "edit" wording is made where ids become names, compared with the model before the write (or the whole batch).
6. Task 2, 2026-12-23, Claude: a `branch_text` without an elsif or case branch is 400, like the other faults of the body's shape.
