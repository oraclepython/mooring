# B-172: Leg 17b2 review minors

- **Status:** done 2026-12-21 (leg 22b, PR #137)
- **Area:** Client and UI
- **Timeline group:** N12
- **Source:** leg-17b2 task and whole-branch reviews (2026-12-12)

Deferred minors: a write answer is stamped with the tab current when the write finishes, not
when it started; a write for the previous entity finishing after an id change can still set
the entity (no sequence guard on writes, only on loads); tab links use the raw id; the
Options and Statements tabs render nothing when a page passes no `scope`; `NewEntity` casts
the `POST /v1/ids` body (type `kind` as the schema's union instead); the class link shows
twice on a subclass's General tab (crumb and form); a lone failover peer or shared network
still offers "Create in draft", which the API always refuses (hint shown; hiding the button
is open); test gaps on the shell (confirm cancel, missing draft ETag, option and statement
writes, batch-only class, subclass and shared-network pages).
