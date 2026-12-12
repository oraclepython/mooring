# B-066: Removing a define parameter the body still reads is accepted

- **Status:** done in leg-07b (Dan: API refuses, importer warns; aeaba4f)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-07b §6

API and importer accept it; dhcpd likely reads the name as an unset variable (empty at run time, silent). Dan to decide; needs a dhcpd probe.
