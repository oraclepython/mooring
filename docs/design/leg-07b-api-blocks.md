# Leg 7b: conditionals, events, functions, expression trees

Status: built 2026-12-01, awaiting Dan's review. Dan asked to finish 8c and 7 (7a, 7b). Decisions
are Claude's calls, logged in §7. Branch: `leg/7b-api-blocks`, stacked on
`leg/7a-api-regions`. Plan: `docs/plans/leg-07b-api-blocks.md`.

## 1. Scope

Architecture §5.5a and §8.2 "Conditionals and events": `if`/`elsif`/`else`,
`switch`/`case`/`default`, `on commit|release|expiry`, `define`, in every
scope that allows them, with expressions as typed JSON trees and a text form
accepted and returned alongside. Class match expressions (7a, text only) gain
the tree form. 7a's interim `path:` parent label for items inside branches is
replaced by block IDs. ns10 uses none of these.

## 2. Decisions (Claude's calls)

| Decision | Cost if wrong |
| --- | --- |
| **Block IDs:** every `If`, `Switch`, `On` and `Define` gets a stable Mooring ID `b-` + 8 hex, on the 7a group-ID mechanism (assigned at import, kept in the model JSON, never rendered, ignored by equiv, carried on reconcile by content then path). `elsif`/`else`/`case`/`default` are addressed inside their block: `…/blocks/{id}/elsif/{n}`, `…/else`, `…/cases/{n}`, `…/default` — the position among the block's own branches is part of the block's structure, not an identifier of a free-standing item | a renumbering of branch paths if the form changes |
| **Routes:** `/v1/{scope}/blocks` (list/POST) and `/v1/blocks/{id}` (GET/PATCH/DELETE) where `{scope}` is any scope that allows blocks (`global`, `subnets/{net}`, `pools/…`, `shared-networks/{name}`, `groups/{id}`, `reservations/{host}`, `classes/{name}`); nested blocks via `/v1/blocks/{id}/blocks` | — |
| **Expression JSON:** `{"call": name, "args": [...]}`, `{"op": "and"|"or"|"="|"!="|"~="|"~~", "left": …, "right": …}`, `{"not": …}`, `{"string": "…"}`, `{"number": n}`, `{"hex": "01:02"}`, `{"option": "space.name"}` (`dhcp.` omitted for the default space), `{"var": name}`; parentheses are not a node (the printer adds them where needed). Every expression field in a request takes either the tree or `{"text": "…"}`; every view returns both (`expr` and `expr_text`) | a client written against an earlier shape |
| Types are checked by the existing expression catalogue (boolean/data/numeric contexts); a type error or a function used where it has no meaning is 422 naming the node path | — |
| Block bodies hold statements and options parsed in the block's context (event blocks allow only their subset, as the catalogue says); comments get anchors `block:<id>` | — |
| Deleting a block with a non-empty body is allowed (it is one statement, not a container of addressable regions) unless it holds nested blocks that are referenced elsewhere — there are none in dhcpd; so a block DELETE removes it whole. Deleting a `define` that is called anywhere is refused (409 naming the callers) | — |
| `path:` labels from 7a become `block:<id>` (+ branch) for items in branches | — |

## 3. Endpoints

See §2 Routes. Writes are in the route table (batchable), OpenAPI parity, secret sweep.

## 4. Progress

The leg is built; see §5 for what each task delivered. The checkpoint table and
the pending Task 3 rulings that stood here are now in §5 and §7.

## 5. Results

- **T1 Expression JSON codec** (c394705..83be639): reviewed and approved.
- **T2 Block IDs** (83be639..491e5f4): the generic Mooring-ID mechanism,
  `b-` + 8 hex, `block:<id>` labels. Reviewed and approved.
- **T3 Conditional and switch blocks** (491e5f4..f704296): fix round 1
  (1b0a7d4..3fdc5f5). A hex case value in a data switch is the string of
  those bytes (GET to PATCH round-trips). The switch `body` is dropped (400
  `no_meaning` at `body`; dhcpd never runs statements before the first
  label). A PATCH changing the switch `expr` re-checks every case at
  `cases[i].value`. A repeated `{"elsif":n}` or `{"case":n}` is 400. No
  spurious `case_type` after a failed expr. The secret sweep covers nested
  block GETs.
- **T4 Event and function blocks** (f704296..2adfc84): reviewed and approved.
- **T5 Class match expressions as trees:** skipped by Dan 2026-12-01
  (backlog B-001). Class expressions stay text-only (7a).
- **T6 Close-out**, split for sonnet into three code parts and these docs:
  - 6b (3fdc5f5..691d47f): new L3 Warning `S-define-hex-param`. A define
    parameter of hex digits only (e.g. `ab`) reads as the number 0xab in the
    body; dhcpd -t accepts it. Statements before a switch's first label were
    already refused at import (L4 no-meaning). Probe: dhcpd function names
    are case-insensitive (fixture `type:define-name-case`, accept). The
    derived group ID is pinned (`g-1b1fc186`). Fix round 1: the check was not
    wired into `Analyze`.
  - 6a (691d47f..3607dc0): deleting a group, subnet, shared network, host or
    class that holds a define called outside it is 409 `called`. Changing an
    `on`'s events or a define's params re-checks nested blocks (422 at
    `body` naming the nested block). Caller labels name the branch
    (`block:ID/elsif/N`, `/cases/N`, `/default`). Define names are compared
    lower-case (regression tests). Mutual recursion is documented.
  - 6c (7865cf0..53d910b): cross-feature batch tests
    (`internal/api/batch7b_test.go`); OpenAPI lists `called` on the five
    region DELETE 409s.
  - Postman update skipped by Dan.
- **Tooling** (7865cf0): `scripts/gate.sh` and the workflow skills under
  `.claude/skills/`.
- **Final whole-branch review** (sonnet, 074a620..2a709f1): Needs fixes, one
  fix wave (2a709f1..6b6c9ab): pool and subclass deletes now also refuse to
  drop a called define (409 `called`, OpenAPI updated); define parameters
  are compared case-insensitively for repeats (`["px","PX"]` is 400). No
  other path removes a region. Gate green.
- **B-066** (5848977..aeaba4f, Dan's call: API refuses, importer warns):
  the pinned dhcpd accepts a define body reading a name that is neither a
  parameter nor set anywhere (`define-read-unbound`, accept); the read is
  empty at run time. New L3 Warning `S-define-unbound-read`; a block write
  that leaves its define with a new unbound read is 422 `unbound_read` (at
  `params` when the write changed them, else `body`). Names an imported
  define already reads do not block other edits. Deleting the `set` a
  define relies on is not guarded (the warning shows it).

## 6. Notes for later legs

- Class match expressions stay text-only (B-001).
- Removing a define parameter that the body still reads is accepted (API and
  importer). dhcpd likely reads it as an unset variable (empty at run time,
  silent). Needs a dhcpd probe. Dan to decide (B-066).
- `semVerdict` counts only Error findings, so a `sem:` accept fixture never
  asserts that its Warning fires (B-067).
- Plan-time decode of model-independent expression errors (optional T3
  minor) was not done (B-068).
- An on/define PATCH re-parses nested statements even when events or params
  did not change. Cost only (B-069).
- B-002 (statements naming custom options): the 7b decision covers body
  statements and functions; still unverified for class match expressions.

## 7. Decision log

1. §2, 2026-12-01, Claude's calls while Dan was away.
2. Task 4, 2026-12-01 (probed on the pinned dhcpd): `dhcpd -t` accepts a
   repeated event, a redefined function, repeated parameters, a call of an
   undefined function and a call with the wrong arity; all fail or shadow
   silently at run time, so the API refuses them at the write (400 for the
   event and parameter lists, 409 `exists` for a second define of a name,
   422 at the call). A define's name or parameter that dhcpd lexes as a
   number (`ab`, `qa`) can never be called or read, so it is a 400. A define
   called outside itself (or a block holding one) is not deleted, renamed
   or given another number of parameters: 409 `called` naming the callers
   (`block:ID`, or the parent label of the calling statement). Body
   statements parse under the innermost `on`/`define` header (its events'
   context; `return` only in a define) with the model's functions declared.
3. Task 3 fix round, 2026-12-01, Claude's calls: a hex case value in a data
   switch is the string of those bytes; the switch has no `body` (400
   `no_meaning`); a PATCH changing the switch `expr` re-checks every case;
   a repeated branch reference (`elsif`, `case`) in one PATCH is 400.
4. 2026-12-01, Claude's call: **correction of 7b-§4.5.** The importer gap
   was stale. dhcpd accepts `define fn(qa) { return "s"; }` and refuses only
   reading `qa` or an all-digit param; the importer already refuses both
   (L4). No L3 Error was added; three `type:define-param-*` fixtures pin the
   verdicts.
5. 2026-12-01, Claude's call: `define fn(ab)` (all-hex param) is a Warning,
   not an Error. dhcpd accepts the file and live confs must import.
6. 2026-12-01, Dan: Task 5 skipped; Task 6 slimmed (no Postman); README
   refresh folded in; all subagents on sonnet.
7. Task 6, 2026-12-01, Claude's call: the plan's two-line Task 6 was split
   for sonnet into 6b (conf), 6a (API), 6c (tests, OpenAPI), 6d (docs).
8. Final review, 2026-12-01, Claude's call: deferred, not fixed before
   merge: the nested re-check covers only statements of nested if/switch
   blocks (a bad change is still a 422, with a generic message); numbers
   above 2^31 wrap in dhcpd (pre-existing, with B-038); the expression
   node cap does not apply to the text form (cost only).
9. B-066, 2026-12-01, Dan: a define reading an unbound name is refused by
   the API (422 `unbound_read`) and a Warning at import
   (`S-define-unbound-read`); dhcpd -t accepts it, the read is empty.
