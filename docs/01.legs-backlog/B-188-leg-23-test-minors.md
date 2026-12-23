# B-188: Leg 23 test minors

- **Status:** done in leg-25 (PR #220)
- **Area:** Process
- **Timeline group:** N9
- **Source:** leg 23c review (M-4, M-5), 2026-12-22

Tests of `internal/api` only; the first three were like this before leg 23.

- `pools_test.go` (wrong range, other subnet, nonsense): the path `/v1/subnets/{id}/pools/…` is no route any more, so the 404 comes from
  the mux and proves nothing about pools.
- `subnets_test.go` (`PUT /v1/subnets/10.9.0.0_24/options/routers`): refused as `invalid_id`, not as an unknown subnet.
- `classes_test.go` ("class first"): accepts 409 or 404 with an unknown subclass, so it passes without the rule it names.
- `server_test.go`: `hostIDs`, `subnetIDs` and `subnetIDsOnly` do what `idOf` does, but give "" for an unknown name.
