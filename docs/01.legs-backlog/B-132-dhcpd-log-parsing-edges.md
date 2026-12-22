# B-132: dhcpd log parsing edges

- **Status:** done in leg-21d (PR #150, 2026-12-22); the newline in DDNS lines → B-187
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b1 reviews

Hardware other than 6 bytes gives no event; octets >255 and upper-case `IN-ADDR.ARPA` unvalidated; the MDL `file.c(N): ` prefix shape is unconfirmed against the binary; check whether dhcpd escapes a client hostname with an embedded newline (a forged log line).
