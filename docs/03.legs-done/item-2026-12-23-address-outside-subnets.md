# Address outside every subnet is refused

- **Delivered:** a reservation with an address in no declared subnet answers 422 naming the address and the subnets, not a bare 500 (issue #171)
- **State:** merged and deployed on ns10: ✅ done 2026-12-23 (PR #180, ns10 524163e; no migration, compose or env change)
- **Backlog:** ~~[B-189](../01.legs-backlog/B-189-address-outside-every-subnet-is-a-500.md)~~

PR #180 was merged while the e2e run was red: its two browser tests could not start (no npm packages in the test worktree). Both passed on the
merged tree before the deploy.
