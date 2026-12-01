# Leg 7b: conditionals, events, functions, expression trees

Status: planned 2026-12-01; Dan asked to finish 8c and 7 (7a, 7b). Decisions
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

## 4. Progress (checkpoint 2026-12-01)

Where the leg stands, so a fresh session can resume without the scratch
ledger.

| Task | State |
| --- | --- |
| 1 Expression JSON codec | done, reviewed and approved (83be639) |
| 2 Block IDs (generic Mooring-ID mechanism, `block:<id>` labels) | done, reviewed and approved (491e5f4) |
| 3 Conditional and switch blocks | built (f704296); review **Needs fixes**; fix round 1 **in progress, uncommitted** in the working tree (`internal/api/blocks_test.go`, `internal/api/views_test.go` — tests written first, no code yet) |
| 4 Event and function blocks | done, reviewed and approved (2adfc84) |
| 5 Class expressions as trees | **skipped** by Dan (backlog B-001) |
| 6 Close-out | not started; **slimmed** by Dan (no Postman); includes the README refresh (backlog B-061) |
| Final review + fix wave | after Task 6 |

**Task 3 fix round 1 — rulings to implement (Claude's calls):**

1. A `{"hex"}` case value in a *data* switch is decoded as a string literal of
   those bytes (renders quoted; GET → PATCH round-trips). Today it is accepted
   and refused late as a path-less 422 `reimport`.
2. Drop the switch `body` field (statements before the first label: dhcpd
   never runs them) from request, view, doc comment and OpenAPI; if sent,
   400 `no_meaning` at path `body`.
3. A PATCH that changes the switch `expr` type re-checks every case of the
   result, each error at `cases[i].value`.
4. Minors: fallback error when a body parse error is not `validate.Errors`;
   refuse a repeated `{"elsif": n}` / `{"case": n}` in one PATCH (400); no
   spurious `case_type` after an expression decode failure; secret sweep also
   GETs `/blocks/{id}/blocks`, `/cases/{n}`, `/default`; optional plan-time
   decode of model-independent expression errors.
5. Importer gap: `define fn(qa) { return qa; }` imports but dhcpd -t refuses
   it (a hex-like parameter reads as a number). Add an L3 Error check with
   `sem:` reject/accept fixtures agreeing with the pinned dhcpd
   (`MOORING_DHCPD=1`).

Note: Task 4 refactored parts of `internal/api/blocks.go` (`declKind` became
`enclosing`, field checks merged into `foreignFields`); read the current code
before fixing.

**Routed to Task 6 (minors from the reviews):**

- Task 2: pin one derived group-ID value in `groupid_test.go`.
- Task 4: when an `on`'s events or a define's params change, re-check nested
  blocks (or name them) instead of a path-less final 422; guard region deletes
  (group, subnet, host) that would remove a called `define` with the same 409
  `called`; mutual recursion between two defines cannot be deleted one at a
  time (document); `defineCallers` messages could name the branch; check
  define-name case handling against the importer.

## 5. Results

(Filled in by the last task.)

## 6. Notes for later legs

(Filled in by the last task.)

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
