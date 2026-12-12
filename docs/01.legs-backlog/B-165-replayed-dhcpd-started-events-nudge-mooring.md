# B-165: Replayed `dhcpd-started` events nudge mooring-leases

- **Status:** open
- **Area:** API
- **Timeline group:** N9
- **Source:** leg-16b review

`LeasesEvent` nudges on every `dhcpd-started`, including old events replayed on reconnect that the gate ignores: one extra read each. Harmless; filter by the gate's basis if it ever matters.
