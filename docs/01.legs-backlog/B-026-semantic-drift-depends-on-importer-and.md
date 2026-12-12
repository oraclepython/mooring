# B-026: Semantic drift depends on importer and `equiv` fidelity

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg-08c §6

A construct the importer normalised away but dhcpd honoured would be overwritten by the next deployment without a warning. Any importer or `equiv` gap is a drift gap. A standing risk to keep in mind on every conf-layer change.
