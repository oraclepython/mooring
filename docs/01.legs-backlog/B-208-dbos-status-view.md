# B-208: A read-only view of the DBOS status

- **Status:** done in leg-33
- **Area:** API
- **Timeline group:** N18
- **Source:** Dan, 2026-12-25 (question: is there a DBOS status to query for ongoing or leftover operations?)

DBOS keeps every workflow's state in `mooring.db` (`workflow_status`) and can list it (`ListWorkflows`). Mooring shows its own operations (Operations > Activity, `GET /v1/operations`), not DBOS's records.

Idea: a read-only answer that lists the workflows that have not ended and names every difference to Mooring's operations, such as a pending workflow whose operation is closed. After a rollback to a version before leg 32, `deployment` workflows can stay pending: such a view would show it.

Dan, 2026-12-25: only once leg 32 is complete. Needs a plan that Dan approves.
