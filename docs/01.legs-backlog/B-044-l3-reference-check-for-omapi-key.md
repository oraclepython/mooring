# B-044: L3 reference check for `omapi-key`

- **Status:** dropped
- **Area:** Conf and semantics
- **Timeline group:** —
- **Source:** leg-06b §6

Dan 2026-11-29: kept as is. Delete of a named key is refused (D7); an `omapi-key` naming an undeclared key can still be written or imported, and `dhcpd -t` refuses such a file.
