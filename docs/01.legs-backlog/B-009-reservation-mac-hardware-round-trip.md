# B-009: Reservation `mac`/`hardware` round trip

- **Status:** done in leg-12 (documented only, Dan)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-06b §6

A GET body PATCHed back is 400 `mac_and_hardware`; non-ethernet hosts give `mac: ""`; an imported `unknown-<n>` type cannot be PATCHed back (visible 400); the `hardware: null` test asserts only 200.
