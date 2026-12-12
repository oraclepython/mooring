# B-024: Helper log line cut can leave part of a raw secret unmasked (M3)

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg-08c §6

A secret straddling the 512-byte cut; theoretical, dhcpd does not log secrets.
