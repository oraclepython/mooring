# B-115: Batch body decoded twice; legacy name paths in opEntity

- **Status:** done in leg-23b (PR #161, 2026-12-22)
- **Area:** Client and UI
- **Timeline group:** N6
- **Source:** leg-14a 6b minors

`handleBatch` decodes the request twice; `opEntity` treats a legacy name path (`/v1/subnets/<name>`) as global scope — check no write route still accepts a name.
