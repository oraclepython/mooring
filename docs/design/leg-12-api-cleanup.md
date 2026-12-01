# Leg 12: API cleanup

Status: built 2026-12-01, awaiting Dan's review. Branch `leg/12-api-cleanup`
from main 81adaf0. Plan: `docs/plans/leg-12-api-cleanup.md`. Chosen by Dan
2026-12-01: the parked API minors (backlog B-002 to B-016), recording leg 11
as done (B-057), B-065 and B-067.

## 1. Scope and Dan's rulings (2026-12-01)

| Item | Ruling | Where |
| --- | --- | --- |
| B-003 malformed subnet key gives 404 | Fix: 400 `invalid_key` | Task 1 |
| B-004 custom definition redefining a built-in name | Stays parked (already loud) | — |
| B-009 reservation `mac`/`hardware` round trip | Document only (OpenAPI) | Task 4 |
| B-057 leg 11 (cut-over) | Record as done; the remaining ns10 items are B-048 and B-053 | Task 4 |
| B-065 no first hand install before the first deployment | Confirmed | Task 4 |
| Leg name | `leg/12-api-cleanup` | — |

## 2. Decisions (Claude's calls)

| Decision | Cost if wrong |
| --- | --- |
| **B-012:** the self-check compares structure first (`render.CompareStructure`: `equiv` changes other than comment changes and free-comment items → 500 `self_check`), then the comment check (422 `anchor_moved`, lost → 500), then the full `render.Compare`. A render defect that changes structure is no longer reported as a moved comment; a moved comment stays 422 (D6). | a moved free comment reported as 500 if the filter missed it (pinned by a test) |
| **B-005:** dropped. The late-option placeholder is shared only if an edit runs twice; `Pipeline.Apply` and the batch run each edit once. The doc comment on `lateOption` records the invariant. | a future retry loop that re-runs edits would share the placeholder |
| **B-010:** dropped. `NewServer` setting the pipeline's `CommentPlaces` is intended (refusals name comments by API anchor) and documented there; the comment id drawn before a refusal is discarded harmlessly. | none |
| **B-011:** one `cst.OnlyHashes` (cst and model use it) and one exported `model.HasKind` (model and render use it). | — |
| **B-002:** closed without a fix (§7.2). | a misleading 422 code for a statement the route does not manage anyway |
| **B-067:** the sem corpus test pins, both ways, which accepted `sem:` fixtures carry a Warning of their named check (`semWarn`). | — |
| **B-008:** the API refuses the long TSIG form at write (`keys.go`, `catalogue.TSIGAlgorithms`), so it is documented (read-back only) and not added to the enum. **B-007, B-013 to B-016:** kept, documented in OpenAPI or earlier leg notes. | — |
| **B-036:** closed, done in leg 2 (`internal/conf/pos`). | — |

## 3. Endpoints

No new routes. Every route with a `{net}` subnet key answers 400
`invalid_key` ("subnet key must be <network>_<prefix> or
<network>_<netmask>") for a malformed key; a well-formed key with no subnet
stays 404. OpenAPI documents this, the long TSIG form and the `mac`/`hardware`
round trip.

## 4. Progress

Built; see §5.

## 5. Results

- **T1 API fixes and coverage** (90faebd, wrap fix 67ed0e3): `findSubnet`
  answers 400 `invalid_key` for a malformed key (`TestSubnetKeyMalformed`,
  including a batch item; `TestSubnetListAndGet` updated from 404).
  `TestCustomOptionOnPool` (B-006: PUT, GET and DELETE of a custom option on a
  pool, also inside the batch that defines it). `TestCustomOptionInExpressions`
  (B-002: `if` blocks at global and subnet level whose expression names a custom
  option defined earlier in the batch). B-005 invariant comment. Clean, no
  fix round.
- **T2 Self-check order** (6840ccf): `render.CompareStructure` plus
  `TestCompareStructure` (before-comment text and a moved free comment are not
  structural; a changed fixed-address is). Pipeline order structure →
  comments → full compare. No pipeline test: a structural render defect cannot
  be induced from `internal/draft`. Clean, no fix round.
- **T3 Conf housekeeping** (300bb28): `cst.OnlyHashes`, `model.HasKind`, the
  private copies removed. `semWarn` pins 7 fixtures (`S-define-hex-param:ab`,
  `S-define-unbound-read:px`, `S-dup-group-name:dup`,
  `S-id-shadow:embedded-warning`, `S-key-algorithm:in-group`,
  `S-key-algorithm:unknown`, `S-subclass-dead:match-if`); RED shown with an
  empty map. The brief wrongly expected `S-subclass-dead:match-if` to stay
  silent (`match if` is no submatch, so the subclass is dead and warns); the
  implementer kept it, correctly. Clean, no fix round.
- **T4 Docs** (controller): OpenAPI (c9462ba), architecture §11 and §13
  (leg 11 recorded done, leg 12 added), backlog, decisions index.

Dispatches: sonnet 3, opus 0. Sonnet shortfalls: none.

## 6. Notes for later legs

- A pool created and an option PUT on that pool in one batch is 422
  `set_twice` (the 6a batch rule, like B-007). Create the pool, then set its
  options in a second request or batch (backlog B-072).
- `parseParent` refuses a malformed subnet key before `findSubnet`, so a
  `parent: "subnet:<bad>"` stays 400 from `parseParent`, unchanged.
- `/v1/{scope}/statements` parses without the model's option definitions.
  That only matters for statements those routes do not manage
  (`set`, `log`, …: 422 `wrong_kind` with a built-in option,
  `invalid_statement` with a custom one). Block bodies parse after the
  definitions (7b).
- A sem fixture that starts or stops warning now fails `TestSemCorpus` until
  `semWarn` (corpus_test.go) is updated.

## 7. Decision log

1. §1, 2026-12-01, Dan: B-003 fixed as 400 `invalid_key`; B-004 parked;
   B-009 documented only; leg 11 recorded as done; B-065 confirmed; leg name
   `leg/12-api-cleanup`.
2. Task 1, 2026-12-01, Claude's call: B-002 closed without a fix.
   `POST /v1/global/statements` with `set v = option local.foo` is 422
   `invalid_statement`, but the same statement with a built-in option is 422
   `wrong_kind`: the route manages only parameters and permits. Statements
   that can carry expressions are written through block bodies, which parse
   after the definitions (an `on commit` body with the same `set` is 201).
3. Task 4, 2026-12-01, Claude's call: B-008 documented, not enum'd (the
   write refuses the long form; it is read-back only, from an import). This
   corrects the plan's first wording ("joins the OpenAPI enum").
4. §2, 2026-12-01, Claude's calls: B-012 structure first; B-005 and B-010
   dropped; B-011 helper homes; B-067 two-way pin.
