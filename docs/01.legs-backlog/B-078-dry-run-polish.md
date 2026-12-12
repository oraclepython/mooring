# B-078: Dry-run polish

- **Status:** parked
- **Area:** Client and UI
- **Timeline group:** Parked minors
- **Source:** leg-10a review M2a/M2c/M4

(a) `Deploying()` is checked after `Preview` released the lock (harmless: random test file name); (b) concurrent dry runs are unbounded `dhcpd -t` runs (authenticated only; a small semaphore later); (c) migration 0007's `audit_log` rebuild resets the AUTOINCREMENT sequence (ids unreferenced).
