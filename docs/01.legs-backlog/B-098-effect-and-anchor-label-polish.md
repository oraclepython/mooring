# B-098: Effect and anchor label polish

- **Status:** done in leg-25 (rest closed, leg-25 decision 9; PR #220)
- **Area:** API
- **Timeline group:** N9
- **Source:** leg-13b §6 (Tasks 5b, 6)

`Effect.kind` has no OpenAPI enum; the omapi-key reference effect subject uses the parent label (id), not a name path; `anchor_label` keeps the `block:<id>` form for blocks.
