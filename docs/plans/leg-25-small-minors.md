# Leg 25: small API, model and ops minors — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development (Mooring: sonnet subagents, briefs per skill `mooring-brief`).

**Progress:** approved by Dan 2026-12-23; in progress.

**Goal:** the real faults among the N9 leftovers are fixed, the others closed with a reason.
Notes and decisions: [`leg-25-small-minors.md`](../design/leg-25-small-minors.md).

Briefs and ledger: `.superpowers/sdd/leg-25-small-minors/`, written after approval. Every task: the test first and seen red, gate, diff read by the
controller (in full for tasks 1 to 6).

## 25a: bugs (one GitHub issue, one `fix/` branch from the latest main and one PR each)

- [ ] **Task 1** (B-190, #172, `internal/helperproto/proto.go`): decision 1. Tests: a server that answers and closes before the client writes gives
  the refusal; one that closes without an answer gives the write error; `TestPeerCredChecked` 3000 times, 48 at once, without a failure.
- [ ] **Task 2** (B-185, `internal/api/blocks_parse.go`, `blocks_write.go`, OpenAPI, `schema.d.ts`): decision 2, API part. Tests: right text; wrong
  text gives 409 `branch_changed` and an unchanged draft; without the field as today; a batch whose earlier step moves the branches is refused, for
  `elsif` and for `cases`; the field on a top-level create is refused as `branch` is.
- [ ] **Task 3** (B-185, same branch as task 2; `BlocksTab.svelte`, `BlockForm.svelte`, `blockbatch.ts`): decision 2, web part. Tests: the write and the
  queued step carry `branch_text`; a branch of a queued block does not; a step queued before this change still works; the 409 is shown.
- [ ] **Task 4** (B-178, `internal/api/operations.go`): decision 3. Tests: a panic after the file was touched gives `interrupted` in the result, the
  operation and the row; a failing read gives `failed`.
- [ ] **Task 5** (B-152, `internal/dnsrec/runner.go`): decision 4. Tests: a store error at each return of `sweepZone` shows in the zone's `last_error`, and the
  next good sweep clears it; the second history error is logged.

## 25b: retention and leases (branch `leg/25b-retention-leases`)

- [ ] **Task 6** (B-077, B-114, `internal/store`, `internal/driftwatch`, `internal/api/audit_agg.go`): decisions 5 and 6. Tests: idle and over-age
  sessions go, a live one stays, also with retention 0; old drift events go, the newest stays however old; retention 0 keeps all; a failing resolve
  leaves no new event.
- [ ] **Task 7** (B-104, B-105, B-164, `internal/api/live.go`, `import.go`, `leases.go`, `leasesnudge.go`): decision 7. Tests: after an adopt that adds a
  subnet its leases carry the new id; the stored counts have no `pruned`, the answer does; two failed reads give one Warn.

## 25c: wording, web, tools and tests (branch `leg/25c-wording-web-tests`)

- [ ] **Task 8** (B-093, B-098, B-099, B-194, `internal/api`, OpenAPI, `schema.d.ts`): a PATCH with the name it already has is summarised as "edit …",
  alone and in a batch; the enum of `Effect.kind` with a test that every kind in the code is in it; the summaries that say "by name"; the sentence on ids.
- [ ] **Task 9** (B-184, B-185, web): decision 10, and `ZoneForm` keeps the name of a queued key that was removed, marked "no longer in the batch".
- [ ] **Task 10** (B-193, B-177; `moor.sh`, `SKILL.md`, `.gitignore`): decision 8, tried without a network: each gated route refuses without `--go`, a dry run
  passes the gate. The three `/cmd/*/` binaries are ignored, the sources are not.
- [ ] **Task 11** (B-188, B-183, B-192; tests in `internal/api`): the four weak tests prove what they name; `NoteLoadedFile` with a file that changes while it is read;
  one filled row each for lease history, notifications and DDNS in the schema test.

## Close-out

- [ ] One sonnet review over the whole leg, one fix round, full e2e.
- [ ] One deploy to ns10 (no migration, compose unchanged). Compare before and after: drift false, warnings the same, lease count the same, dhcpd not restarted.
- [ ] Tracking and checkpoint; the entries of decision 9 get their status.

## Order and risks

- 25a, then 25b, then 25c. Task 3 follows task 2; task 8 follows task 2 (both change the OpenAPI file); task 9 follows task 3 (same form).
- Task 6 deletes rows. The newest drift event and live sessions are pinned by tests, and the data backup of the upgrade covers the first run.
- Task 2 could refuse a good step if the text the web holds is not the one the API compares. Both come from the same view function, and a test
  sends back what a GET answered.
- Rollback is the old image and, for the deleted rows, the data backup.
