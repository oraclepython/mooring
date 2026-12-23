# B-173: Leg 17c1 review minors

- **Status:** done (22e part, PR #143; the rest closed, leg-25 decision 9)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-17c1 task and whole-branch reviews (2026-12-13)

Deferred minors: global-item provenance matches `equiv` paths whose `#n` ordinal can shift,
and reads at most 1000 global history entries; the reservation `lifecycle` filter hides
draft-only hosts, and a lifecycle read error fails the list; the Settings page keeps stale
notes when `GET /v1/impact` fails, two loads can race, and items sit in Other until the
catalogue loads; an unknown permit gets N8; `semantic.Chain`/`Effective` rebuild the model
index per target; one target's evaluation error fails the whole `/v1/impact` (skip it
instead); request structs accept and ignore `last_change`; verbatim words are shown
unredacted (as `GET /v1/global` `other[]` already does); `/drift` keeps listing differences
after Reconcile until reloaded; impact test gaps (redaction, pool counts). Details:
[`../design/leg-17c1-settings-dhcp.md`](../design/leg-17c1-settings-dhcp.md) §4.

Outcome so far: stale notes, racing loads, Other while loading, unknown permit, one target failing `/v1/impact`, `/drift` after Reconcile and the impact test gaps done in leg 22e (PR #143); lifecycle filter and `last_change` accepted (ruling 22-23). Still open: provenance ordinals and the 1000-entry limit, `Chain`/`Effective` index per target, verbatim words unredacted ([leg-22 notes §5](../design/leg-22-ui-polish.md)). Moved from N12 to N9 on 2026-12-21: what is left is model and API work.
