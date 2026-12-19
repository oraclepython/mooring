# B-146: Events MAC filter is case-sensitive

- **Status:** done in leg-21
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b3 T4

`GET /v1/dhcp-events?mac=` compares exactly; dhcpd logs lower case, so a MAC typed in capitals finds nothing. Lower-case the query (and the web's live filter with it).
