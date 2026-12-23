# B-195: A nested block cannot be added to an empty switch branch

- **Status:** done (PR #222, 2026-12-23)
- **Area:** API
- **Timeline group:** N14
- **Source:** leg 25 task 2, 2026-12-23; issue #214

`POST /v1/blocks/{id}/blocks` into a `cases/N` or `default` branch without a statement answers 500 `self_check` ("id not recovered"); nothing is
stored. With a statement in the branch it works. Older than leg 25. Needs its own `fix/214-…` branch.

**Fixed 2026-12-23 (PR #222, ns10 d3abab9).** The cause was in the importer, not in the POST route: the parser keeps a `case` or `default` label in
the header of the block it heads, and the marker scan (`findMarkers`) took the label for the block's keyword. The block's `mooring-id` was dropped as
misplaced and the render self-check refused the write. So any write that left an `if` or `switch` right after a label failed, not only this one. The
scan now skips the labels (`catalogue.SplitLabel`).
