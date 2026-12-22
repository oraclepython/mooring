# B-168: Blocks editor in the UI

- **Status:** done 2026-12-22 (leg 22f, PR #145)
- **Area:** Client and UI
- **Timeline group:** N12
- **Source:** leg-17b notes, ruling 10 (2026-12-12)

The entity pages' Blocks tab is read-only in 17b (the blocks' text from `GET …/blocks`). Editing blocks (if/elsif/else, switch, on) from the UI needs its own editor; the API already supports it.

Outcome: `if`, `switch`, `on` and `define` blocks are created, edited, nested and deleted on the Blocks tab, applied to the draft or queued in the batch, with step editing. Expressions and body lines are text fields (ruling 22-18). Minors: [B-185](B-185-22f-review-minors.md).
