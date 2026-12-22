# B-132: dhcpd log parsing edges

- **Status:** open (IPv4 check and `in-addr.arpa` any case done in leg 21c, PR #147; left for 21d: the probe of the MDL prefix and of an embedded newline)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b1 reviews

Hardware other than 6 bytes gives no event; octets >255 and upper-case `IN-ADDR.ARPA` unvalidated; the MDL `file.c(N): ` prefix shape is unconfirmed against the binary; check whether dhcpd escapes a client hostname with an embedded newline (a forged log line).
