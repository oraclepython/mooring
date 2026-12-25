# B-204: Leg 29a review minors

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg 29a review, 2026-12-25

Known and harmless today; the first three matter only with automatic deletion on (it is off).

1. The user deploys a draft holding Mooring's staged deletion between two reads of the same engine pass, and another host is due: the new deletion replaces the staged row and the earlier hosts are not announced.
2. Switching deletion off clears the staged row while the change is still under a user's edit; a later deployment of that draft is not announced.
3. The loop guard of the revision walk and the "row already gone" branch have no test.
4. The first save after a settings change fails: the retry is held by the stale brake when more than half of the hosts are due. It holds, it never removes.
5. Adopt save fails, the row update succeeds, then the history line's update fails: the answer says the row stays running, although it is applied. Older than the leg.
