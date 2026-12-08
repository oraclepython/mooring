# Leg 15a: config prep — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: superpowers:subagent-driven-development
> (project rule: every subagent on sonnet, `model: sonnet`; briefs per skill
> `mooring-brief`; controller verifies each task). Steps use `- [ ]`.

**Goal:** make ns10's config ready for the DNS lifecycle: Mooring can carry
`ddns-hostname = <expression>` (dynamic `dyn-` names), every reservation has a
`ddns-hostname` that follows renames, and checks flag what is still missing;
then Dan deploys `deny client-updates` and the `dyn-` pool lines.

**Architecture:** resume the parked `fix/param-expressions` work (catalogue
part done) for the model/import/render/equiv and API part; add reservation
`ddns_hostname` handling in `internal/api/reservations.go`; add ns10 profile
warnings; add the field to the web reservation form.

**Tech stack:** Go (static, gate `scripts/gate.sh`), Svelte web (`--web`),
pinned dhcpd image for `-t` runs.

**Spec:** `docs/design/2026-12-08-dns-lifecycle-design.md` §2 (D3, D7), §8,
§13 #6, §9 (15a). Notes: `docs/design/leg-15a-config-prep.md`.

## Global Constraints

- Branch `leg/15a-config-prep` from main a7ae16d. Never push to main; merge
  only on Dan's explicit go.
- Never touch ns10 without Dan's explicit go per step (Task 5).
- `ddns-hostname` expression for dynamic pools, verbatim:
  `ddns-hostname = concat("dyn-", binary-to-ascii(10, 8, "-", leased-address));`
- `deny client-updates;` replaces `allow client-updates;` (global).
- Synthetic ids in paths; names never in URIs.
- Gate must print `gate: green` (with `--web` when web/ changes; the dhcpd
  step runs when `internal/conf` changes).

## Review Focus

1. A reservation renamed whose `ddns-hostname` differed from its old name:
   the value must stay (only an equal value follows). Test in Task 2.
2. `ddns-hostname` given explicitly as empty string `""`: refused (422), not
   stored as an empty name. Test in Task 2.
3. The `dyn-` expression round-trips byte-for-byte through import → render
   and passes `dhcpd -t` (pinned image). Test in Task 1.
4. A host with `ddns-hostname` set by expression (not text): the API shows it
   read-only as text of the expression and does not overwrite it on rename.
   Test in Task 2.
5. Existing ns10 hosts without `ddns-hostname`: import still succeeds
   (warning, not error), so the live file is never refused. Test in Task 3.

---

### Task 1: `= expression` on server parameters (resume `fix/param-expressions`)

**Files:** as in `docs/plans/fix-param-expressions.md` on branch
`fix/param-expressions` (Tasks 2 and 3; Task 1 is done: commits f4d89c5,
2fa163a; d69f514 holds Task 2's RED tests and pre-change goldens).

**Interfaces:** Produces: `model.Param` carries an expression value
(name chosen in that plan); render emits `keyword = <expr>;` verbatim; equiv
compares expressions structurally.

- [ ] Step 1: rebase `fix/param-expressions` onto `leg/15a-config-prep`
  (resolve conflicts; the catalogue commits stay), then merge it into the leg
  branch.
- [ ] Step 2: execute that plan's Task 2 (model, import, render, equiv) from
  its RED tests; watch them fail first.
- [ ] Step 3: execute that plan's Task 3 (semantics and API check).
- [ ] Step 4: add test `TestDynHostnameExprRoundTrip` (model package): a pool
  containing the Global-Constraints expression imports, renders byte-for-byte
  equal, and the file passes the pinned `dhcpd -t` (gate dhcpd step).
- [ ] Step 5: gate green; commit `conf: '= expression' on server parameters (leg 15a, resumes fix/param-expressions)`.

### Task 2: reservation `ddns_hostname` (API)

**Files:** Modify `internal/api/reservations.go` (request struct near :300,
`hostView` near :165, write path near :384 and `setOne` near :583);
`internal/api/openapi.json`; tests `internal/api/reservations_test.go`.

**Interfaces:** Consumes Task 1's expression value. Produces JSON field
`ddns_hostname` on reservations: string (text value) or read-only
`{"expression": "<text>"}` when set by expression.

Rules (spec §8.3, §13 #6):
- POST without `ddns_hostname` (or null): set to the reservation `name`.
- `ddns_hostname: ""` → 422 code `invalid_ddns_hostname`, path `ddns_hostname`.
- PATCH `name` from A to B: if `ddns_hostname` text == A, it becomes B; any
  other value (different text or expression) stays.
- PATCH `ddns_hostname` explicit → set as given (validated like a host label).
- A host whose `ddns-hostname` is an expression cannot be changed through
  `ddns_hostname` (422 `wrong_kind`, "set by expression; edit the statement").

- [ ] Step 1: tests `TestReservationDDNSHostnameDefault`,
  `…FollowsRename`, `…KeepsDifferentOnRename`, `…EmptyRefused`,
  `…ExpressionReadOnly` with the rules above; watch fail.
- [ ] Step 2: implement; update OpenAPI; regenerate web schema (`gen:api`).
- [ ] Step 3: gate `--web` green; commit `reservations: ddns_hostname defaults to the name and follows renames (leg 15a)`.

### Task 3: checks

**Files:** `internal/profile/ns10/*.go` (follow the existing ns10 checks'
pattern), tests beside them; `internal/conf/semantic` only if a generic check
is cleaner (builder's choice, report it).

New findings (all **Warning**, so import of the live file never fails):
- `ns10-ddns-hostname-missing`: a host with a fixed address and no
  `ddns-hostname`. Message names the host.
- `ns10-client-updates`: global `allow client-updates` (or default) while
  `ddns-updates on`. Message: "dhcpd lets clients write their own A record;
  use deny client-updates".
- `ns10-dyn-name-missing`: a pool (dynamic range) in a DDNS subnet without a
  `ddns-hostname` statement. Message names the subnet.

- [ ] Step 1: tests per finding (positive + negative) on small fixtures; the
  anonymised `testdata/conf/ns10-anon.conf` now yields exactly the expected
  counts (record them in the test); watch fail.
- [ ] Step 2: implement; gate green; commit `profile/ns10: warn on missing ddns-hostname, client-updates, dyn names (leg 15a)`.

### Task 4: web reservation form

**Files:** `web/src/lib/components/ReservationForm.svelte` (:66 name field
pattern), `web/src/lib/reservation.ts`, tests in
`web/src/routes/reservations/reservations.test.ts`.

- [ ] Step 1: test: the form has a "DNS hostname" field, empty on create
  (hint: "defaults to the name"), filled on edit; an expression value is shown
  read-only; a changed value is sent as `ddns_hostname`.
- [ ] Step 2: implement; gate `--web` green; commit `web: DNS hostname on the reservation form (leg 15a)`.

### Task 5: ns10 config (Dan's go for each step; via skill `mooring-api`)

Only after the leg is merged and deployed (README §11, Dan's go).

- [ ] Step 1: draft: global `allow client-updates` → `deny client-updates`;
  dry run; show Dan the diff.
- [ ] Step 2: draft: the Global-Constraints `ddns-hostname` line in each
  dynamic pool; dry run; diff to Dan.
- [ ] Step 3: backfill `ddns_hostname` for hosts the Task 3 warning lists
  (value = name), diff to Dan.
- [ ] Step 4: with Dan's go: deploy; check `GET /v1/drift` (drift false,
  dhcpd loaded) and validate (the three new warnings now 0).

## Ride-alongs

B-116, B-121, B-125 move to 15b (design §9 allowed "ride along"; 15a is kept
to config prep).
