# B-126: `Effective(pool)` for a shared-network pool sees sibling subnets

- **Status:** dropped (leg 24: not a bug, pinned by a test; limits in B-191)
- **Area:** Conf and semantics
- **Timeline group:** N7
- **Source:** leg-15a Task 3

For a pool directly in a shared-network body, `semantic.Effective` also takes statements of the sibling subnets. Check against dhcpd's scope chain (the leased address's subnet group may legitimately apply) and fix or document. The ns10 dyn check works around it.
