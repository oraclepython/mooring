# B-207: Leg 31 minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 31, its review and fixes, 2026-12-25

Known. The first four can only give a change set the wrong label; none starts a deployment.

1. A change that is undone in the draft before the draft is deployed leaves its open change set as "done": the draft that held it was deployed, the change itself is not live.
2. A reconcile with a pending draft marks only change sets that need attention. One that is still `running` with its outcome decided (moments after a start, or while its close is retried) is missed; a later deployment then closes it as "discarded".
3. A person's deployment within milliseconds after an answer "deploy", before the change set's own begins, ends the change set as `failed` although the change is live.
4. A person who deploys and then edits the draft before the change set's own deployment begins: also `failed` although the change is live.
5. Batches and DNS record work do not show who started them: it is not stored.
6. On a narrow screen the header is crowded and wider than the page (issue #272).
