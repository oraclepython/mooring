# Durable operations: lifecycle, deployments, batches

Status: **engine decided, design proposed** (2026-12-24). Dan: Mooring uses
**DBOS**, "for batches, dns and the rest of proposals", with its tables in
`mooring.db`. The DHCP server he plans beside Mooring is a larger plan for
later and not part of this. Nothing is built; each slice still needs its leg
notes, a plan and Dan's approval.
Backlog: [B-203](../01.legs-backlog/B-203-durable-operations.md).

Asked by Dan, 2026-12-24: a design for the lifecycle engine that also covers
every place where several changes must happen in a resilient manner: batches
with several steps, DNS lifecycle removals, deployments. It started from the
question whether Mooring should use DBOS (durable workflows for Go).

## 1. Summary

- An **operation** is a piece of work with several steps, written down in the
  database as it goes. After a crash, Mooring reads what was done, checks what
  is really there, and then finishes, stops safely, or asks Dan.
- Three kinds use it: **stale and delete** (lifecycle), **deploy and restore**,
  and **change set** (a batch, its deployment and its DNS follow-up).
- A batch itself stays one transaction, all or nothing (arch-14). It gains
  safe retries, and can be the first step of a change set.
- **Engine: DBOS** (durable workflows for Go), inside `mooring-api`, with its
  tables in `mooring.db`. No new server, container or database file.
- DBOS remembers the steps. It cannot know whether dhcpd really restarted, so
  Mooring adds checks for that (§3.2).
- This does not enable anything: automatic deletion stays **off**.

**Not goals:** several API instances, Postgres, replacing the draft, changing
what the DNS runner or the deployer do in each step.
**It has failed if** a restart of the API restarts dhcpd or overwrites
`dhcpd.conf` without Dan's word, does an outside effect twice where that
matters, or leaves work unfinished without saying so.

## 2. What happens today when Mooring stops in the middle

A planned stop is already covered: the API waits for a running deployment
(up to 330 s). The gaps are a crash, a kill or a power cut. They come from
reading the code at cabf5e2; **none has been reproduced yet**, so slice A
starts with a failing test for each.

| # | Where | Stop between | Result today |
| --- | --- | --- | --- |
| G1 | `internal/api/lifecycle_engine.go:199` `markStale`, and `markActive` | the stale mark and its history entry, notification or DNS sweep (four separate writes) | The host is stale, but the entry and the notification never come: the next pass sees the mark and skips it. The DNS part heals, because a start queues a full sweep. |
| G2 | `lifecycle_delete.go:238` | the draft change and the staged row | The engine takes its own change for an open draft of Dan's, and waits until he deploys or resets it. |
| G3 | `lifecycle_delete.go:57` | the finished deployment and its notification | "Already deployed" is only logged. The `lifecycle-deleted` notification never comes. |
| G4 | `internal/deploy/deploy.go:347` `Install` | the rename and the restart, or the restart and the ready check | The row says `interrupted`. The new file is live, and dhcpd may run the old one or be stopped. Dan has to work out which. |
| G5 | `internal/draft/deploy.go:118` | dhcpd being ready and the draft moving to the new base | dhcpd serves the new file, Mooring calls it drift. `POST /v1/live/adopt` repairs it, if Dan knows to. |
| G6 | `internal/draft/deploy.go:118` to `:291` | the new base and the final row | The row says `interrupted` although it was applied, so it cannot be restored. Its change history is lost **with no gap reported**: `HistoryCheckUnrecorded` looks only at `applied` rows. |
| G7 | `internal/api/batch.go:148` | the saved batch and the answer | The change is there, but a retry gets 412 and the client cannot tell whether its batch went in. |
| G8 | web, batch then deploy | the two requests | Nothing links them. The draft stays open and visible, but the intent to deploy is gone. |
| G9 | `internal/api/operations.go` | anything | The deploy console's steps are only in memory: empty after a restart. |

Already sound, and kept as it is: the DNS job queue. A job stays queued until
it is done, retries with a growing delay, and compares with the DNS server
before each change, so repeating it is safe.

## 3. The model

### 3.1 Records

DBOS keeps the workflow, its steps and their results in its own tables. Mooring
adds one table for what DBOS does not know:

| Table | Fields |
| --- | --- |
| `operations` | `id` (`op=<uuidv7>`, synthetic; also the DBOS workflow ID), `kind`, `state`, `subject` (ids), the outside step under way and the API start that began it, the problem found, actor, via, optional `request_key` with the body's SHA-256, created, updated, finished |

Operation states: `running`, `needs_attention`, `done`, `failed`, `cancelled`.

**No secrets in DBOS.** It stores inputs, results and errors as plain text. They
hold ids, ETags, SHA-256 values and masked problems only; the model with its
TSIG keys stays in the revision, where it already is.

### 3.2 Two kinds of step

1. **Database step** (`RunAsTransaction`). Mooring's change and DBOS's record of
   the step are committed in **one transaction**. It happened completely or not
   at all; there is nothing to recover.
2. **Outside step** (`RunAsStep`: a file, dhcpd, DNS). After a crash DBOS runs
   an unfinished step **again** (tested, §7.1). So each one is preceded by a
   database step that writes "about to do this, in this start of the API". When
   the step runs and finds an intent from an **earlier start**, it does not act:
   it runs its **probe**, which looks at the real thing and answers *done*, *not
   done* or *cannot tell*.

DBOS's automatic retries stay off for steps that touch dhcpd or its file.

### 3.3 Rules after a restart

1. *Done*: record it and go on. *Not done*: the kind's table (§4 to §6) says
   whether to run it or stop. *Cannot tell*: `needs_attention`. Never guess.
2. Mooring never restarts dhcpd or replaces `dhcpd.conf` on its own because
   it came back up. Reading, and finishing its own records, is allowed.
3. Conditions are checked again: ETag, drift, still due, deletion still on.
4. `ApplicationVersion` is set by hand and raised only when a kind's steps
   change. DBOS leaves unfinished work of another version alone, without a word
   (tested, §7.1), so at each start Mooring lists such work and moves it to
   `needs_attention`. It is never dropped in silence.
5. `needs_attention` raises an error notification and shows what was found,
   with the actions that make sense.

`needs_attention` **ends** the workflow; Dan's answer starts a new one, which
probes first. So no workflow waits for days across upgrades.

**At start:** Mooring's migrations, then DBOS's; the version check above; the
helper and the DNS runner; only then `dbos.Launch`, which resumes work at once.
The deploying flag is held from the beginning if a deployment is found open.
`recoverInterrupted` keeps cleaning up leftover test files.

**Polling.** DBOS asks the database about once a second whether there is work
(§7.1). Dan chose it knowing that; it is an exception to his no-polling rule,
for DBOS's own loops only. Mooring's code still waits for events and due times
and adds no polling: no DBOS queues or schedules where a kick will do.

## 4. Lifecycle

### 4.1 Going stale, and active again

| Step | Kind | What |
| --- | --- | --- |
| 1 `mark` | database | the mark, the history entry, the notification and a DNS job per zone, **all in one transaction** |
| 2 `dns` | waits | for the runner to say those jobs ended; run again after a crash, it reads the jobs first. A failing job keeps its own retries |
| 3 `close` | database | the outcome: records removed (or restored), or which are left and why |

- Step 1 alone closes G1. The notification then says "DNS records are being
  removed"; the outcome is recorded when it is true. Today both say
  "removed" before the DNS server was asked.
- The host is seen again during step 2: the operation is `cancelled` and the
  "active again" one starts. The DNS runner works from the present state, so
  whatever was removed comes back.
- The stale brake and the "watch record broken" hold are checked before an
  operation is created, as now.

### 4.2 Deleting reservations (off, and stays off)

| Step | Kind | What | After a crash |
| --- | --- | --- | --- |
| 1 `stage` | database | draft revision **and** operation in one transaction (closes G2); replaces the `lifecycle_staged` row | nothing to do |
| 2 `recheck` | database | deletion still on, hosts still due, draft unchanged, no lost DHCPACK | run again |
| 3 `deploy` | outside | the deployment of §5 as a child operation | §5 decides |
| 4 `close` | database | notification, lease subnets (closes G3) | run again |

If the recheck fails, the staged change is reset as today. If deletion is
turned off meanwhile, the operation is cancelled and its own draft change is
taken back, provided nobody changed the draft since.

## 5. Deployments and restores

The steps and the checks stay those of `deploy.Install`. Each is now stored,
so the deploy console survives a restart (G9): it reads DBOS's steps.

| Step | Kind | Probe after a crash |
| --- | --- | --- |
| 1 `prepare` | database | not needed: ETag, drift check, row, and the SHA-256 of the old and new file |
| 2 `test` | outside | none: it changes nothing. Leftover test files are removed at start, as now |
| 3 `backup` | outside | is this deployment's backup there, with the old file's SHA-256? |
| 4 `install` | outside | SHA-256 of the live file: old, new or neither |
| 5 `restart` | outside | did dhcpd start after step 4, by the helper's events and the dhcpd load check? |
| 6 `ready` | outside | is dhcpd running on the live file? |
| 7 `record` | database | new base, row `applied` and change history **in one transaction** (closes G6) |

What the probes together lead to:

| Live file | dhcpd | Mooring does | Says |
| --- | --- | --- | --- |
| old | any | closes it as `failed`; the draft is kept | "nothing was installed" |
| new | started after the install, ready | runs step 7 (closes G5) | "applied; finished after a restart of Mooring" |
| new | still on the old file, or stopped | **waits for Dan**: *Finish* (restart dhcpd) or *Put the old file back* (restores the backup, restarts) | error notification |
| neither | any | waits for Dan; it is drift | error notification |
| unreadable, or the helper does not answer | any | waits for Dan, probes again when the helper is back | error notification |

- Stop during the automatic put-back of a refused file: the same table; the
  live file's SHA-256 tells which file won.
- *Finish* and *Put the old file back* probe again before they act.
- While an operation needs attention, a new deployment is refused, and the
  refusal links to it.
- A restore is the same operation with another source revision.
- A record-only deployment is steps 1 and 7.

## 6. Batches

### 6.1 The batch itself

It stays one transaction. The operations in a batch are **not** separate
durable steps: that would allow half a batch, which arch-14 rules out, and
swaps that are only valid at the end would fail.

New: an optional **`Idempotency-Key`** header (closes G7), stored with the
SHA-256 of the body in the same transaction as the revision.

| Retry | Answer |
| --- | --- |
| same key, same body | the first answer's result, marked as repeated; nothing is applied |
| same key, other body | 422 |
| the first try was refused | tried again as new: only success is stored |

The key is looked up before `If-Match`. Keys are kept for 24 hours. The web
page sends one per press of the button.

With DBOS, the batch is a workflow with one database step. Its input is the
operation's id and the body's SHA-256, **never the body**, which can hold a key
secret. If the API stops before that step commits, nothing was applied: the
operation is `cancelled` and the client's retry is a new try. A batch is never
applied later, on its own, to a draft that may have moved.

### 6.2 Change set: batch, deploy, follow-up

For "make these changes and put them live" as one thing (closes G8):

| Step | Kind | After a crash |
| --- | --- | --- |
| 1 `stage` | database | all or nothing |
| 2 `validate` | outside | run again; it changes nothing |
| 3 `deploy` | outside | deployment not begun: **waits for Dan** ("staged, not deployed": *Deploy* or *Discard*). Begun: §5 |
| 4 `dns` | waits | for the jobs of the zones that changed |
| 5 `close` | database | one result: what changed, the deployment, DNS done or left |

- Proposed as `POST /v1/change-sets`, with the batch's body, answered 202 with
  the operation. It starts from an **empty draft** only, so *Discard* can
  never throw away other work.
- If step 2 or 3 is refused, the draft keeps the change, as a refused
  deployment does today.
- DNS trouble in step 4 does not undo the deployment. The change set ends
  `done` with the leftovers listed; the DNS runner keeps trying.

## 7. Engine: DBOS

### 7.1 What was tested

A throwaway program, 2026-12-24, on a copy of cabf5e2 with DBOS Go v1.11.0.
It ran Mooring's migrations, one `ent` transaction and one outside step, was
killed at chosen points and started again. Never near ns10. The crash tests
ran with DBOS in `mooring.db` and in a file of its own; both passed.

| Question | Result |
| --- | --- |
| `ent` writes inside a DBOS transaction | Works, with a small adapter. Killed inside or right after the transaction: the row was there exactly once |
| Kill between two steps | Resumed by itself at the next start; the finished step did not run again |
| Kill inside an outside step, after the effect | The step **ran again**: two effects. Hence the probes of §3.2 |
| Sharing `mooring.db` | Refused at first: both have a table `notifications`. **Works once ours is renamed** |
| Stopping DBOS | Leaves the database handle we gave it open |
| Idle load | About 480 SQL statements a minute, 120 of them starting a write transaction, with no work at all |
| Restart with another application version | The workflow stayed `PENDING`: not resumed, and nothing was logged about it |
| Size of `mooring-api` | 32.7 MB to 39.6 MB (+21 %) |
| SQLite driver | The same as ours, `modernc.org/sqlite` v1.62.0 |

### 7.2 Setup

- **One database.** DBOS gets Mooring's own open handle to `mooring.db`
  (`SQLiteSystemDB`), and the same handle is the datasource. DBOS then commits
  our change and its record together, without a second table.
- **Rename** Mooring's `notifications` table to `mooring_notifications`, by a
  migration. The API's names do not change. Going back to an older Mooring
  means restoring the data backup.
- **Name clashes later.** DBOS uses general names (`queues`, `streams`, ...) and
  on SQLite we found no way to prefix them. A test opens a fresh database with
  both sets of migrations; the DBOS version is pinned and raised on purpose.
- **Transactions.** The store's `tx` joins a DBOS transaction when the context
  carries one, so the same store methods work inside and outside a workflow.
  Checks and rendering run before it opens: SQLite has one writer at a time.
- **Backups and preserved copies** need no change: there is one database. A
  copy also holds DBOS's records, see §8.
- **No Conductor**, no DBOS account, nothing sent off ns10.

### 7.3 To prove in slice B (leg 29b)

- The idle polling does not slow Mooring's writes, measured in a container with
  the limits of ns10's.
- DBOS's log lines go through Mooring's logger and carry no secrets.

### 7.4 Considered: a journal of our own

Two tables and a small runner in Mooring: no polling and no new dependency, but
recovery code that we would have to write and prove ourselves. Not chosen (Dan,
2026-12-24). Steps and probes are plain functions that do not know the engine.

### 7.5 Later: the DHCP server

Dan plans a DHCP server written in Go beside Mooring and expects DBOS to bring
more there. It is a larger plan of its own, to be tackled later. Nothing here
prepares for it or waits for it.

## 8. API, web, clean-up, tests

- `GET /v1/operations` (paged, by state and kind) and `GET /v1/operations/{id}`
  with steps; `POST /v1/operations/{id}/resolve` with the action chosen. Changes
  go out on the existing event stream.
- Web: under the existing Operations menu, no new menu. An operation that
  needs attention also shows as a band, as drift does.
- Finished operations, and their DBOS records, go after 30 days with the other
  clean-ups. One that is open or needs attention is never removed.
- A database put back from a backup can hold an operation that was running
  then. It is probed like any other; for a deployment the live file decides.
- **Tests:** for each step, a run killed before the effect, after the effect
  and after the record, then started again; run in parallel, each in its own
  folder. Deployments also against a real dhcpd container in the e2e suite.

## 9. Decisions

Dan, 2026-12-24: implement DBOS "as you proposed, for batches, dns and the rest
of proposals". Claude reads that as a yes to the recommendations in 2 to 4;
they are repeated in the plans, so Dan can still change them there.

| # | Question | Claude recommends |
| --- | --- | --- |
| 1 | Engine | **Decided (Dan, 2026-12-24): DBOS**, in `mooring.db` |
| 2 | New file is live, but dhcpd did not start on it | **Ask you**, with an error notification. The alternative, finishing by itself, brings DHCP back sooner if dhcpd is stopped, but restarts it without you |
| 3 | Everything succeeded and only Mooring's record is missing | **Finish the record by itself**: it touches nothing on ns10 |
| 4 | Change sets (§6.2) | **Yes, but last**: the new feature here; the rest repairs gaps |

## 10. Slices

Each is useful alone and deployable alone. None starts without leg notes, a
plan and Dan's approval.

| Slice | What | Closes |
| --- | --- | --- |
| A (leg 29a) | Failing tests for G1, G2, G3 and G6, then the fixes that need no engine: one transaction for the stale mark, one for the staged deletion, the lost notification, one for the new base and the row's status | G1, G2, G3, G6 |
| B (leg 29b) | DBOS in Mooring (§7.2, §7.3): table rename, adapter, start order, version check, `operations`, clean-up. First user: batches with `Idempotency-Key` | G7 |
| C | Going stale and active again, with the DNS records | the rest of §4.1 |
| D | Deployments and restores, with the probes; then the automatic deletion's steps (it stays off) | G4, G5, G9, §4.2 |
| E | Change sets | G8 |

**A first**: its transactions become database steps later. Batches are the first
user of DBOS (Dan, 2026-12-24) and DNS comes before deployments, so that DBOS
proves itself where a mistake cannot stop DHCP.
