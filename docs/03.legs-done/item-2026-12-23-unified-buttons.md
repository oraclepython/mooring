# One look for edit, delete and batch buttons

- **Delivered:** `RowActions` draws Edit · Delete… · Add delete to batch for options, statements, comments, blocks and entity pages, in columns that line up from row to row; the item's name is only in the accessible name. Comments adds and cancels like the other editors. All button styles (with hover, press and focus states) live in `theme.css`; `web/src/buttons.test.ts` keeps components from styling their own
- **State:** merged and deployed on ns10: ✅ done 2026-12-23 (PR #194, ns10 76e458d; more room before the buttons: PR #196, ns10 f70b939; no migration, compose or env change)
- **Backlog:** — (asked by Dan, 2026-12-23)
