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
