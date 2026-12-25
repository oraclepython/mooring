# B-205: Leg 29b minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 29b, 2026-12-25

Known and harmless today.

1. A request that ends while it waits for another one with the same `Idempotency-Key` is logged as a 500.
2. At the first start on ns10 `mooring-leases` pushed before the API was listening: one ERROR line, and the leases were stored 0.1 s later. Starting DBOS may have made the API's start a little longer; not measured.
3. The process dies after a batch was refused for a locked database and before DBOS's step was refused too: the next start closes that batch as cancelled and says so. Nothing was applied, which is true.
4. Once a save has begun, the request waits for its outcome without a limit.
