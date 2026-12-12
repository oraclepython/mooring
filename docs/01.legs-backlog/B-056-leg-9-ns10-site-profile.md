# B-056: Leg 9: ns10 site profile

- **Status:** 9a done in leg-09a; 9b done in leg-9b (merged and deployed 2026-12-05)
- **Area:** ns10
- **Timeline group:** —
- **Source:** arch §13; leg-09a

Profile mechanism and the `ns10` profile (§5.7); acceptance: dhcpres C2/pair/twin behaviour reproduced on the ns10 fixture. Split by Dan 2026-12-03: 9a (mechanism, ranges, checks) built; 9b re-scoped by Dan 2026-12-05: reservation pairs dropped (per-device filtering moves to a separate AdGuard Home mechanism of Dan's); 9b = leases mirror + history + free-address grid ([design](../design/2026-12-05-leases-and-grid-design.md)).
