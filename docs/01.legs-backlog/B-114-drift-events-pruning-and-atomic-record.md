# B-114: `drift_events` pruning and atomic record+resolve

- **Status:** done in leg-25 (PR #219)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-14a final review M7

The table is never pruned (tie to audit retention); `DriftRecord` and the resolve of the previous row are two statements, not one transaction.
