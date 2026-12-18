# B-175: Per-host deletion race leaves deletions in the draft

- **Status:** done in leg-18b
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** leg-18a final review M1

When a draft edit races the per-host deletion fallback (`ErrPrecondition` after some hosts were applied), the applied lifecycle deletions stay in the open draft with no staged row; `lifecycle-delete-waiting` reports it, and a later manual deploy ships them together with the human's edit. List the pending lifecycle ids in the waiting notice's detail, or reset only the lifecycle changes.
