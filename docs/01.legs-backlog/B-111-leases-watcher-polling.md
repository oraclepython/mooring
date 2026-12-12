# B-111: Leases watcher polling

- **Status:** done, leg 16b (2026-12-12): API triggers the reads; 5-min safety net kept
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** leg-14a §6

`mooring-leases` polls (safety net 5 min, helper status); Dan's rule: no polling unless no way around it. Review separately; 14a keeps its behaviour.
