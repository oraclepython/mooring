# B-114: `drift_events` pruning and atomic record+resolve

- **Status:** open
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-14a final review M7

The table is never pruned (tie to audit retention); `DriftRecord` and the resolve of the previous row are two statements, not one transaction.
