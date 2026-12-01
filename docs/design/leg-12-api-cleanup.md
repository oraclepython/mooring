# Leg 12: API cleanup

Status: in progress (started 2026-12-01). Branch `leg/12-api-cleanup` from
main 81adaf0. Plan: `docs/plans/leg-12-api-cleanup.md`. Chosen by Dan
2026-12-01: the parked API minors (backlog B-002..B-016), recording leg 11 as
done (B-057), B-065 and B-067.

## 1. Scope and Dan's rulings (2026-12-01)

| Item | Ruling | Where |
| --- | --- | --- |
| B-003 malformed subnet key gives 404 | Fix: 400 `invalid_key` | Task 1 |
| B-004 custom definition redefining a built-in name | Stays parked (already loud) | — |
| B-009 reservation `mac`/`hardware` round trip | Document only (OpenAPI) | Task 4 |
| B-057 leg 11 (cut-over) | Record as done; remaining ns10 items are B-048, B-053 | Task 4 |
| B-065 no first hand install before the first deployment | Confirmed | Task 4 |
| Leg name | `leg/12-api-cleanup` | — |

## 2. Decisions (Claude's calls)

| Decision | Cost if wrong |
| --- | --- |
| **B-012:** the self-check compares structure first (`equiv` changes other than comments and free comments → 500 `self_check`), then the comment check (422 `anchor_moved`, lost → 500), then the full compare. A render defect that changes structure is no longer reported as a moved comment; a moved comment stays 422 (D6). | a moved free comment reported as 500 if the filter misses it (a test pins it) |
| **B-005:** dropped. The late-option placeholder is shared only if an edit runs twice; `Pipeline.Apply` and the batch run each edit once. A comment at `lateOption` records the invariant. | a future retry loop re-running edits would share the placeholder |
| **B-010:** dropped. `NewServer` setting the pipeline's `CommentPlaces` is intended (refusals name comments by API anchor) and documented there; the comment id drawn before a refusal is discarded harmlessly. | none |
| **B-011:** one `cst.OnlyHashes` (cst and model use it) and one exported `model.HasKind` (model and render use it). | — |
| **B-002:** verify with tests (a block expression and a statement naming a custom option defined earlier in the batch). Fix only if they fail. | — |
| **B-067:** the sem corpus test pins, both ways, which accepted `sem:` fixtures carry a Warning of their named check. | — |
| **B-008:** the long TSIG form `hmac-md5.sig-alg.reg.int` joins the OpenAPI enum. **B-007, B-013 to B-016:** kept; documented (OpenAPI or leg notes already). | — |
| **B-036:** closed, done in leg 2 (`internal/conf/pos`). | — |

## 3. Results

Filled in by the last task.
