# Leg 15a: config prep — notes

Status: plan written 2026-12-08; Dan approved writing it ("write, approved").
Built 2026-12-10 ("15a plan approved, build it"), Tasks 1–4; merged (PR #45,
main 8c9dac4) and deployed to ns10 2026-12-10. Task 5 (ns10 config) done
2026-12-10 with Dan's go: deployment `01a260b7`, dhcpd reloaded, drift false.
Branch `leg/15a-config-prep` from main a7ae16d. Plan:
`docs/plans/leg-15a-config-prep.md`. Design:
`docs/design/2026-12-08-dns-lifecycle-design.md` (§8, §9).

## 1. Scope

- Mooring must carry `ddns-hostname = concat("dyn-", …);` (D7). It cannot
  today: import refuses `keyword = expression` (`L2-args`), the gap recorded
  in the parked `fix/param-expressions` (catalogue part done; model part at
  RED). Task 1 resumes it.
- Reservations: `ddns_hostname` defaults to the name, follows a rename when
  equal, refused when empty (§8.3, §13 #6).
- ns10 warnings for what is still missing; Dan then deploys the config.

## 2. Rulings (Claude's calls)

- 15a-1: the three new findings are Warnings, never Errors, so the live file
  always imports. Cost if wrong: a missing `ddns-hostname` is not refused on
  import (the API still refuses it on writes).
- 15a-2: B-116, B-121, B-125 ride along in 15b instead of 15a, to keep 15a
  to config prep.
- 15a-3: an expression-valued `ddns-hostname` is read-only through the
  reservation field; it is edited as a statement.

## 3. Endpoints

- `GET/POST/PATCH /v1/reservations[/{id}]`: new field `ddns_hostname`.
  Reads a string (text value), `{"expression": "<text>"}` (set by a
  statement, read-only) or `null` (none). Writes: a string sets it; `null`
  sets it to the name; omitted on POST defaults to the name (unless the
  statements carry an expression); `""` → 422 `invalid_ddns_hostname`; an
  object → 400 `read_only`; set on an expression host → 422 `wrong_kind`; a
  text `ddns-hostname` in `statements` → 422 `wrong_kind` at `statements[i]`.
  A rename moves it only when it equals the old name exactly.
- Global statements: replace/delete now tell different expressions apart.

## 4. Progress

Done; see §5. Ledger (scratch): `.superpowers/sdd/leg-15a-config-prep/`.

## 5. Results

| Task | What | Commits | Review |
| --- | --- | --- | --- |
| 1a | `model.Param.Expr`: import, render, equiv, validate (Args xor Expr); the dyn- expression round-trips byte for byte and passes `dhcpd -t` | 1beec54 | controller verify |
| 1b | Semantic `Value.Computed`; Warning `S-computed-param` (S-ddns-zone decides per host, warns only when the computed value matters; options by expression count); `ddns-local-address4/6` expression warning; API statement match compares expressions | 5b7d796, 7fe3758 | sonnet, 1 fix round |
| 2 | Reservation `ddns_hostname` (§3); an expression in `statements` replaces the text one | cace254, 7fd4cb3 | sonnet, 1 fix round |
| 3 | ns10 Warnings `ns10-ddns-hostname-missing`, `ns10-client-updates`, `ns10-dyn-name-missing` (subnet and shared-network pools). ns10-anon: 0, 1, 2 | 1f49a5b, 329c6da | sonnet, 1 fix round |
| 4 | Web: "DNS hostname" on the reservation form; an expression shows read-only | 44b772e | controller verify |
| final | Whole-branch review (sonnet): no Critical/Important; OpenAPI documents the refusals | b6179ad | clean |
| 5 | ns10 config (`deny client-updates`, dyn- expression in the pools) | — | after merge and deploy, Dan's go |

Subagents: sonnet 11, opus 0. No sonnet shortfall.

## 6. Notes for later legs

- Task 5 done 2026-12-10 (deployment `01a260b7`): `deny client-updates;`
  and the dyn- expression in both pools; the 15a ns10 warnings cleared, only
  the 7 `ns10-dns` warnings remain (B-103).
- `semantic.Effective(pool)` for a pool directly in a shared-network also
  sees sibling subnets' statements (B-126); the ns10 dyn check works around it.
- Backlog from reviews: B-126..B-131.
- `fix/param-expressions` is folded into this leg (B-033 done).

## 7. Decision log

1. Plan, 2026-12-08, Claude: rulings 15a-1..15a-3 (§2).
2. Build, 2026-12-10, Claude: Task 1 split into 1a (model/render/equiv) and 1b
   (semantic/API); `TestDynHostnameExprRoundTrip` lives in render.
3. Build, 2026-12-10, Claude: brief rulings R-a..R-j for `ddns_hostname`
   (text pulled out of `statements` like `client_id`; expression stays a
   statement; `null` = the name; `""` refused; rename follows only an exact
   equal text value).
4. Task 2 review, 2026-12-10, Claude: an expression `ddns-hostname` sent in
   `statements` replaces the host's text one (the statement is the explicit
   edit; dhcpd would silently take one of two). Cost if wrong: a client that
   meant both gets one. Dan, 2026-12-10: keep it for now and see how it
   works in practice (the `dyn-` expression is meant for pools; on a host
   it is an edge case).
5. Task 2 review, 2026-12-10, Claude: an object `ddns_hostname` is 400
   `read_only`, like every other `read_only` (corrects R-e's 422).
6. Task 3 review, 2026-12-10, Claude: shared-network pools get
   `ns10-dyn-name-missing` ("a pool in shared-network <name> has no
   ddns-hostname; …"); the host check runs only with global DDNS on; an
   inherited `ddns-hostname` silences the pool check (subnet pools). Cost:
   a group-level name may hide a pool Dan wanted explicit.
7. Final review, 2026-12-10, Claude: merge-ready after the OpenAPI fix
   (b6179ad); all other minors to backlog.
8. Checkpoint, 2026-12-10, Claude: Task 5 recorded as done (it was
   deployed 2026-12-10 with Dan's go; the notes still said pending).
