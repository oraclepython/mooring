# B-012: Reorder `commentCheck` after `render.Compare`

- **Status:** done in leg-12 (structure first)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-07a §6

Today a render defect that changes structure surfaces as 422 `anchor_moved`, which can mislead.
