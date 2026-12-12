# B-155: First real DNS write before turning writes on

- **Status:** done (2026-12-11: writes on; the live sweep wrote 42 records and overwrote `xboxswired` .25 → .5 against Technitium; leg-15d §5)
- **Area:** ns10
- **Timeline group:** —
- **Source:** leg-15d §6

Only the in-process fake has exercised RFC 2136 prerequisites (whole-RRset value-dependent, NXRRSET). Before `MOORING_DNS_WRITES=on` on ns10: one supervised add + delete of a test record against Technitium, then read `/v1/dns/findings`.
