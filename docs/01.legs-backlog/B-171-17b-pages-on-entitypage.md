# B-171: Move the 17b entity pages onto EntityPage

- **Status:** done 2026-12-21 (leg 22b, PR #137)
- **Area:** Client and UI
- **Timeline group:** N12
- **Source:** leg-17b2 notes, ruling 2 (2026-12-12)

Leg 17b2 built one entity-page shell (`EntityPage.svelte`) and used it for every DHCP
config page; the reservation, subnet and pool pages of leg 17b still carry their own copy of
the plumbing (load, PATCH/DELETE with the draft ETag, write answer, step state, tabs). Move
them onto the shell so a fix lands once (e.g. 17b2's id-change reset, which the 17b pages
lack), and the write answer follows ruling 3 there too (closes the last B-169 minor).
