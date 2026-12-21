# B-084: Gate schema check compares to the index

- **Status:** done 2026-12-21 (leg 22c, PR #139)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-10b ledger

`git diff` (worktree vs index): a regenerated, unstaged `schema.d.ts` fails; compare to HEAD instead.
