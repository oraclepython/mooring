# Leg 14b: the subnet ranges panel

Status: **planned, awaiting Dan's review of the plan** (2026-12-05).
Spec: [`2026-12-05-drift-watch-and-ranges-design.md`](2026-12-05-drift-watch-and-ranges-design.md) §9, §11.5, §11.7, §12.1. Plan: [`../plans/leg-14b-ranges-panel.md`](../plans/leg-14b-ranges-panel.md).
Builds on leg 14a ([notes](leg-14a-drift-watch.md) §6: Stage runs `driftGate`). Backlog: B-109.

## 1. Scope

A backend Stage check `POST /v1/draft/batch/check` (the staged step's own range values, plus the 14a drift gate on the whole candidate batch); on the subnet page a **Ranges** panel (static, reservation and every pool range as rows, each with only **Stage**) and a strip of the subnet's addresses; e2e with Dan's C3 case. Out: Apply on the panel (spec §9: no Apply); overlap between ranges at Stage (the batch test's C3, spec §9); a Stage check behind every other "Add to batch" button (backlog, ruling 14b-8); pools or subnets that exist only in the batch (no panel; the page's batch-only branch is unchanged).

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
| 14b-8 | The endpoint is generic (any batch step: plan + edit + drift gate; range rules only for the two range steps); this leg wires it to the panel only. "Add to batch everywhere asks the backend" → new backlog item at checkpoint | keeps the leg to its spec | — |
| 14b-9 | Rows show the queued value when a step targets them (marked `staged · step N`), else the draft value; static/reservation rows only when `GET /v1/profile` names `ns10` | Dan sees what the batch will do | — |
| 14b-10 | The strip is one bar from network+1 to broadcast−1, segments proportional, drawn semi-transparent in the order static, reservation, pools; no overlap marking or text (overlap is the backend's answer) | anti-goal "no check decided in the browser" | a less telling strip |
| 14b-11 | e2e: the stack runs with `MOORING_PROFILE=ns10` **if** every existing e2e test stays green with it (probe in Task 5); otherwise the Playwright spec covers pool rows and Dan's C3 case is covered by the Go API tests of Task 2 | the C3 case needs the profile; the shared stack must not change other tests' meaning | the browser path of the ns10 rows untested end to end |

## 3. Acceptance

`scripts/gate.sh --web` green; Go e2e (`MOORING_E2E=1 go test ./deploy/e2e -count=1`) green, including Dan's case: pool moved to .112–.253 is accepted at Stage, the batch test alone refuses C3; with the reservation shrunk to .20–.111 staged too, the batch test passes.

## 4. Progress

Planned; nothing built.

## 5. Results

## 6. Notes for later legs

## 7. Decision log

1. 2026-12-05, Dan (spec §9, notes §7): one panel, Stage only, Stage is a backend call with the step's own values plus the drift trial merge; overlap at batch test; built after 14a.
