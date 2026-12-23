# B-196: Leg 25 review minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 25 review (M1 to M4) and task 3, 2026-12-23

- Nested blocks with the same text still share their button names: `BlocksTab` numbers only top-level blocks, since nested ones are loaded by their cards.
- A queued nested create whose branch has moved shows the 409 in its step edit, which has no branch field: remove the step and queue it again.
- A batch that renames a → t → a words the second step "edit", as names are compared with the model before the batch.
- `openapi_answers_test.go` only logs a list that is empty; the rows for lease history, notifications and DDNS could go missing unseen.
- `openapi_effectkinds_test.go` reads the constants of `internal/draft` only, not the profile kinds converted there.
