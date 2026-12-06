# Leg 14b: the subnet ranges panel

Status: **built** (2026-12-05); Dan: "open pr, merge and deploy as needed".
Spec: [`2026-12-05-drift-watch-and-ranges-design.md`](2026-12-05-drift-watch-and-ranges-design.md) §9, §11.5, §11.7, §12.1. Plan: [`../plans/leg-14b-ranges-panel.md`](../plans/leg-14b-ranges-panel.md).
Builds on leg 14a ([notes](leg-14a-drift-watch.md) §6: Stage runs `driftGate`). Backlog: B-109, B-112, B-117.

## 1. Scope

A backend Stage check `POST /v1/draft/batch/check` (the staged step's own range values, plus the 14a drift gate on the whole candidate batch); on the subnet page a **Ranges** panel (static, reservation and every pool range as rows, each with only **Stage**) and a strip of the subnet's addresses; the same Stage check behind every "Add to batch" and "Update step" in the web (Dan); B-117 (start-up drift check retried); B-112 (way-out hint when a hand edit overlaps the draft itself); e2e with Dan's C3 case. Out: Apply on the panel (spec §9: no Apply); overlap between ranges at Stage (the batch test's C3, spec §9); pools or subnets that exist only in the batch (no panel; the page's batch-only branch is unchanged).

## 2. Rulings (Claude's calls, made while planning)

| ID | Ruling | Why | Cost if wrong |
| --- | --- | --- | --- |
| 14b-1 | `POST /v1/draft/batch/check`, body `{"operations": [...], "step": i}`: `operations` is the batch **as it would be after staging** (the staged step appended, or put in place of the queued step it replaces), `step` its index | one shape covers append and replace; the backend sees exactly what the batch test will see | one endpoint change + one web helper |
| 14b-2 | Stage applies `operations[0..step]` (edits only) to a copy of the draft head and checks the step's ranges there; no L3, no profile checks, no `dhcpd -t` | overlap is the batch test's job (spec §9); earlier steps may create or move what the step lands in | a refusal that only shows at batch test |
| 14b-3 | Own-value codes (422): `invalid_range` (existing: parse, or last below first), `range_outside_subnet`, `range_network_address`, `range_broadcast_address`; paths `operations[i].static_range`, `operations[i].reservation_range`, `operations[i].ranges[k]` | reuses the existing `invalid_range`; three new codes say exactly which rule | OpenAPI churn |
| 14b-4 | Any refusal of another step of the candidate batch (plan, edit, drift overlap) refuses the Stage too, path `operations[j]`; the row shows "step j+1 of the batch: …" | the batch is one transaction (Dan); "nothing queued" stays true | Stage blocked by an unrelated bad step until it is fixed or removed |
| 14b-5 | Answer 200 `{"step": i, "warnings": [Finding]}`; `If-Match` required (412 on a moved head) | spec §11.5; warnings carry the `drift` warning only | none |
| 14b-6 | Static and reservation rows stage one `PUT /v1/profile/subnets/{id}` carrying **both** ranges (the other one at its staged-or-draft value); staging the second row replaces the queued PUT (same as spec §11.7 for pools). A PUT with only one key would delete the other | PUT replaces the whole entry | — |
| 14b-7 | Pool rows stage `PATCH /v1/pools/{id}` with the pool's whole `ranges` list (`dynamic_bootp` kept per range); a queued PATCH on the same pool gets its `ranges` key replaced, its other keys kept | spec §11.7; a pool PATCH from the pool page may already be queued | — |
| 14b-8 | The endpoint is generic (any batch step: plan + edit + drift gate; range rules only for the two range steps). **Dan:** every queue action of the web goes through it — `AddToBatch` (append) and `StepActions`/`finishStep` (replace at the step's index) — refusal shown beside the button, nothing queued | Dan: solved once and for all | a bad step already queued blocks further Stage (14b-4) until fixed or removed |
| 14b-9 | Rows show the queued value when a step targets them (marked `staged · step N`), else the draft value; static/reservation rows only when `GET /v1/profile` names `ns10` | Dan sees what the batch will do | — |
| 14b-10 | The strip is one bar from network+1 to broadcast−1, segments proportional, drawn semi-transparent in the order static, reservation, pools; no overlap marking or text (overlap is the backend's answer) | anti-goal "no check decided in the browser" | a less telling strip |
| 14b-11 | e2e: the stack runs with `MOORING_PROFILE=ns10` **if** every existing e2e test stays green with it (probe in Task 8); otherwise the Playwright spec covers pool rows and Dan's C3 case is covered by the Go API tests of Task 2 | the C3 case needs the profile; the shared stack must not change other tests' meaning | the browser path of the ns10 rows untested end to end |
| 14b-12 | B-117: `filewatch.Options.OnStart` returns `bool`; `false` resets `last` to the zero `Stat`, so the next safety-poll tick sees a change and calls `Changed` (the I1 retry path). With the safety poll off there is no retry, as for I1; the README says so | B-117 text; no new timer (Dan's no-polling rule) | a failed start-up check stays unshown with the poll off |
| 14b-13 | B-112: a `drift_overlap` error at `draft[i]` gets the suffix "; this change is already in the draft: discard the draft or edit dhcpd.conf back"; `GET /v1/drift` `current` gains `draft_overlap: [{index, reason}]` (trial merge of the draft ops alone; only for kind `drift`, current base, replayable draft; else `[]`); the drift store re-reads `GET /v1/drift` on every `drift` event and after a discard; the band shows "Your draft overlaps this hand edit (change N): discard the draft or edit dhcpd.conf back" with a link to `/draft/diff` | the backend decides, the band displays | one trial merge per `GET /v1/drift` while drifted |

## 3. Acceptance

`scripts/gate.sh --web` green; Go e2e (`MOORING_E2E=1 go test ./deploy/e2e -count=1`) green, including Dan's case: pool moved to .112–.253 is accepted at Stage, the batch test alone refuses C3; with the reservation shrunk to .20–.111 staged too, the batch test passes.

## 4. Progress

Leg complete on `leg/14b-ranges-panel`; see §5.

## 5. Results

Built by sonnet implementers (12 dispatches + 2 fix resumes, 0 opus), each task verified by the controller (gate, diff read); whole-branch review by sonnet (C0, I1, M7), one fix wave (two rounds), scoped re-review.

| Task | What | Commits |
| --- | --- | --- |
| 1 | `stageRangeErrors`: a staged range's own values (IPv4, order, inside the subnet, not network/broadcast); `model.InSubnet`/`Broadcast` shared with ns10 | fc59093 |
| 2 | `POST /v1/draft/batch/check` (plan, edits up to the step, own values, drift gate; writes nothing); OpenAPI | fffcea1 |
| 3 | B-117: `filewatch.Options.OnStart` returns bool; a failed start-up drift check is retried on the next safety-poll tick; README | ed9700f |
| 4 | B-112: `draft[i]` overlaps carry the way out; `GET /v1/drift` `current.draft_overlap`; `mergeWithDrift` shared with `driftGate` | 167ef49 |
| 5 | Web: `stage.ts`; every Add to batch and Update step asks the backend first; e2e helper waits for the async queue | c848fed, ca348c2 |
| 6 | Web: Ranges panel and address strip on the subnet page; ranges sent as typed (fix round 1) | b4b7a0c, 9143e08 |
| 7 | Web: drift band names a draft overlap; one `GET /v1/drift` per event or discard | 4e5df30 |
| 8 | e2e: `TestEndToEndRangesPanel` (own ns10 stack: Dan's C3 case, broadcast, draft overlap) and `ranges.spec.ts`; band wraps | 296981f, f669bfb |
| Final | Review fixes: panel loads all-or-nothing, Stage disabled until loaded and while any Stage runs, load-time ETag as If-Match (I1 + round 2); e2e option refusal proven (M1); `GET /v1/drift` logs and keeps `[]` on a merge error (M2); `stage()` serialised (M5) | cd71bef |

Fix rounds: T6 1, final wave 2 rounds; others 0. No sonnet shortfall. f669bfb carries the amended content of the Task 8 commit (the pre-amend commit had been pushed; force push not used).

### After the merge (2026-12-05/06, each merged and deployed with Dan's go)

| Item | Commits | What |
| --- | --- | --- |
| Deploy | merge edf73bd (PR #36) | ns10 0de9560 → edf73bd |
| #37 | af68ec7, 43e3224, ab1968b, ca157af, merge 010cfbc (PR #38) | Dan: after a hand edit and a reconcile (or a record-only deployment) nothing said whether the running dhcpd had loaded the file. `GET /v1/drift` gains `dhcpd {state, started_at, file_changed_at}`: `stale` when the live file's ctime is later than isc-dhcpd's StartedAt + 10 s, else `loaded`; `not_running`, `unknown`. SSE event `dhcpd` after every deploy and restore; the web draft bar shows an alert band for `stale` and `not_running`. README §8b; e2e `TestEndToEndDhcpdLoaded`. ns10 edf73bd → 010cfbc (backups `data.bak-edf73bd`, `.env.edf73bd`); after the upgrade: drift false, dhcpd `loaded` |

## 6. Notes for later legs

- Stage is the gate for every queued step in the web; a stale bad step in the batch blocks further Stage until fixed or removed (ruling 14b-4).
- Open minors: B-118 (Stage skips the base-id check), B-119 (412 after planning), B-120 (steps after a replaced one not edited at Stage), B-121 (panel not refreshed on drift/draft change), B-122 (overlapping loads; a thrown Stage).
- dhcpd accepts host names in address options, so Stage accepts e.g. `routers not-an-address` (no defect).
- Leg 10d no longer carries "site profile (ranges)".
- dhcpd load check (#37) limits: an identical rewrite or a chmod of the live file reads `stale` until a restart; a hand `docker restart` sends no `dhcpd` event (the next drift read or event shows it); a hand edit within 10 s of a dhcpd start is not flagged (backlog B-123, B-124).

### Open questions for Dan (2026-12-06)

1. Accept 010cfbc on ns10? Then the edf73bd images and `data.bak-edf73bd`, `.env.edf73bd` can be removed (with Dan's go).
2. A restart button in the web (B-124)?
3. A backlog item so the ns10-C3 refusal names the subnet and the addresses?
4. Merge this checkpoint branch (`docs/14b-postdeploy-checkpoint`) into main?

Answers (Dan, 2026-12-06): 1. accepted; the edf73bd images and `data.bak-edf73bd`, `.env.edf73bd` were removed from ns10 the same day (Dan's go). 2. yes, plan it (B-124 stays open as a planned item). 3. yes: B-125. 4. yes: PR and merge.

## 7. Decision log

1. 2026-12-05, Dan (spec §9, notes §7): one panel, Stage only, Stage is a backend call with the step's own values plus the drift trial merge; overlap at batch test; built after 14a.
2. 2026-12-05, Dan: plan approved; B-117 and B-112 join the leg; the Stage check goes behind every queue action of the web in this leg ("so it becomes solved once and for all").
3. 2026-12-05, Claude: rulings while executing (ledger R1–R7): shared-network pool case dropped (R1); Stage re-marshals operations for `planBatch` (R2); Stage audited like any request (R3); Task 5 runs the web e2e (R4); `draft_overlap` index is the stored-op index, so the band shows the reason, not "change N" — corrects ruling 14b-13's wording (R5); e2e ns10 via a per-test stack, no probe — replaces 14b-11's probe/fallback (R6); final review: fix I1, M1, M2, M5, backlog M3, M4, M6, M7 (R7).
4. 2026-12-05, Dan: "open pr, merge and deploy as needed".
5. 2026-12-05, Dan: #37 is a ticket fixed now, not a backlog item ("create a ticket and tackle it now").
6. 2026-12-05, Claude: #37 detection compares the live file's ctime with isc-dhcpd's StartedAt from the helper's read-only status (no new privilege, no stored state); no restart button (a restart stays Dan's step, detect and report meets the silent-failure rule; asked Dan). The wastrachan/dhcpd entrypoint runs `chown -R /config` at each start (ctime moves 70–140 ms after StartedAt), so `stale` needs ctime > StartedAt + 10 s; cost: an edit within 10 s of a start is not flagged.
7. 2026-12-06, Dan: "merge deploy": PR #38 merged (010cfbc), ns10 upgraded edf73bd → 010cfbc. The edf73bd images and backups stay until Dan accepts 010cfbc.
8. 2026-12-06, Dan: 010cfbc accepted, edf73bd images and backups pruned on ns10; restart button wanted later (B-124 planned); C3 message to name subnet and addresses (B-125); merge this checkpoint.
