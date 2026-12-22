# B-174: Leg 17c2 review minors

- **Status:** done 2026-12-21 (leg 22e, PR #143)
- **Area:** Client and UI
- **Timeline group:** N12
- **Source:** leg-17c2 task and whole-branch reviews (2026-12-17)

Deferred minors: `MOORING_DRIFT_SAFETY_POLL=off` with `MOORING_DRIFT_SAFETY_POLL_S=90` seeds
`drift_safety_poll_seconds` as 60 (`LoadConfig` drops the seconds when the poll is off); no
test of the audit-prune and DNS-sweep interval resets themselves, and the stored-row path is
tested for five settings only; `staleFinding` is unit-tested, its leases-grid caller is not;
`RunAudit` registers a settings hook per call (hooks cannot be removed; one call in
production); the Leases list formats `ends` when it loads, so a time-display change shows
after a reload; `scripts/gate.sh`'s web step fails while a regenerated `schema.d.ts` is
uncommitted (note it in the `mooring-brief` template). Details:
[`../design/leg-17c2-mooring-options.md`](../design/leg-17c2-mooring-options.md) §5–§6.

Outcome: the gate and `schema.d.ts` in leg 22c (PR #139); the rest in leg 22e. `staleFinding`'s caller was already tested; one `RunAudit` hook per call accepted (ruling 22-23); no DNS-sweep reset test (the sweep has no interval loop in `internal/api`).
