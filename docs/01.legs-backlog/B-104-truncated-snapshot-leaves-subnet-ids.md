# B-104: Truncated snapshot leaves subnet ids

- **Status:** done in leg-25 (PR #219)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-9b §6

A truncated snapshot changes no lease, so `subnet_id` is not refreshed until the next complete one; and no recompute after a live adopt or import. Both self-heal on the next snapshot.
