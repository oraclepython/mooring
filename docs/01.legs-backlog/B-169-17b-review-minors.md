# B-169: Leg 17b review minors

- **Status:** done 2026-12-21 (leg 22e, PR #143)
- **Area:** Client and UI
- **Timeline group:** N12
- **Source:** leg-17b whole-branch review (2026-12-12)

Deferred minors: text-type statement values and option items carry dhcpd's quotes; the
options catalogue drops options with no effect in a scope, so the UI's "no effect" note never
shows; `q` is ignored on comments, watches, deployments and revisions; subnet `usage`
re-implements the grid's counting instead of sharing it; `infinite` is accepted for
`ddns-ttl`, `ping-timeout` and `ping-cltt-secs` (dhcpd's `T` format allows it; meaningless);
`ping-timeout-ms` keeps the lease-time grammar (only its type changed), not checked against
dhcpd's `stables.c`; the write answer (warnings, effects) shows on every tab of the subnet,
pool and Global pages, while the reservation page keeps it on General.

Outcome: write answer per tab in leg 22b (PR #137); the rest in leg 22e. Text values keep dhcpd's quotes (accepted, ruling 22-22); `ping-timeout-ms` was already right.
