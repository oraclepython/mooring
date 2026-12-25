# Leg 34: every long list has pages — notes

Status: design and [plan](../plans/leg-34-pagination.md) approved by Dan, 2026-12-25. Item: N19 ([B-212](../01.legs-backlog/B-212-pages-on-every-list.md)).

**Goal:** every list that can grow long pages like Operations > Deployments: "1–25 of 142", Prev, Next, "Per page" starting from the default page size of the settings, and page and filters in the address.
**Not in this leg:** new filters (except the search on Revisions), sorting by column, page numbers to click.

## 1. Findings (main dc930f8)

- Revisions, Lifecycle and Comments load everything; their API lists take `limit` and `offset` already.
- DHCP events, History (also the History tab of an entity), Notifications and DNS findings (also on a reservation) load 100 rows (25 on a reservation) and add more with "Load more". The live log has "Older" and "Newest". Their API lists only take a cursor.
- Every API list answers `page.total` already.

## 2. Approaches

- **Offsets in the API, one shared pager in the web (chosen by Dan).** Any page can be opened from the address, as on Deployments.
- Prev and Next over the existing cursors: no API change, but no page in the address and no "Per page" that keeps the place. Not like Deployments.
- Load everything and page in the browser: events and history grow without a useful bound.

## 3. Rulings (Dan approved the design; the details are Claude's calls)

1. `offset` is added to `GET /v1/dhcp-events`, `/v1/history`, `/v1/notifications`, `/v1/dns/findings` and `/v1/log`. The cursors stay. Offset (above 0) and a cursor together answer 400 `invalid_combination`. `page` also says `offset` and `limit`.
2. One helper, `pagedList`, holds the page logic of `ListPage` (address, dropped late answers, step back from a page past the end), and `ListPage` uses it too.
3. The pages: Revisions, DHCP events, Live log, DNS findings, Lifecycle, History, Notifications, Comments; and the History tab of an entity and the DNS findings of a reservation.
4. On a list inside another page (findings of a reservation) the page is not kept in the address.
5. Live lists (events, log, notifications): page 1 takes each new row at the top and stays at the page size. On later pages the rows stand still and a line says "N new" with a button to the first page.
6. After the event stream was down, page 1 is read again; a later page only counts what is new. A page is read whole each time, so the notice "some events may be missing" is no longer needed.
7. Lifecycle and DNS findings are states, not feeds: a change reads the page shown again.
8. Filters stay as they are; applying one goes to page 1. Revisions gets the search of Deployments. The Comments filter asks the API, so it covers all comments.
9. "Mark all read" and the bell keep counting all notifications. The Lifecycle counts keep covering all reservations.
10. A queued batch step that edits a comment which is not on the page shown reads that comment by its id and shows it first.
11. The log keeps 1000 lines, so its total never passes 1000 while lines arrive.
12. No migration, no new setting, no new menu.
