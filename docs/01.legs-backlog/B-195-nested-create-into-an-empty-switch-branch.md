# B-195: A nested block cannot be added to an empty switch branch

- **Status:** open
- **Area:** API
- **Timeline group:** N14
- **Source:** leg 25 task 2, 2026-12-23; issue #214

`POST /v1/blocks/{id}/blocks` into a `cases/N` or `default` branch without a statement answers 500 `self_check` ("id not recovered"); nothing is
stored. With a statement in the branch it works. Older than leg 25. Needs its own `fix/214-…` branch.
