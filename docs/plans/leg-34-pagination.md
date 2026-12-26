# Leg 34: every long list has pages — plan

Status: done, 2026-12-25 (PR #281). Approved by Dan, 2026-12-25. Notes and rulings: [leg-34-pagination.md](../design/leg-34-pagination.md).

**Goal:** every long list pages like Operations > Deployments.
**Architecture:** the API lists that only knew cursors also take `offset`; the web gets one helper, `pagedList`, taken out of `ListPage`, and every list page uses it with the existing `Pager`.
**Stack:** Go, ent over SQLite; SvelteKit 3 (Svelte 5 runes), vitest, Playwright.
**How:** sonnet subagents, one per task, in order; the controller checks each; one review of the whole branch; then PR, merge, deploy (Dan's standing approval, 2026-12-18).

## Constraints for every task

- Test first. Times are shown with `fmtTime` only. No polling.
- An answer to an older request never replaces a newer one. A failed read keeps the rows and shows the problem.
- The pager is `web/src/lib/components/Pager.svelte`, unchanged. Per page starts at `$mooring?.settings.page_size ?? 25`.
- Existing cursor clients of the API keep working.

## Review focus

1. A page past the end (rows pruned, filter narrower) goes to the last page, not to an empty table.
2. Going back in the browser restores the page, the filters and the filter inputs.
3. A live row that arrives while a page is being read is neither lost nor shown twice.
4. A filter applied on page 3 starts at page 1.
5. Typing in a search box does not lose letters or the focus when the address changes.

## Task 1: offsets in the API

Files: `internal/api/page.go`, `dhcpevents.go`, `history.go`, `notifications.go`, `dns.go`, `log.go`, `openapi.json`; `internal/store/store.go`, `dhcpevents.go`, `history.go`, `dns.go`, `lifecycle.go`; `internal/logsub/logsub.go`; `web/src/lib/api/schema.d.ts` (generated).

Produces: `?offset=` on the five lists of ruling 1 and `page: {total, next, offset, limit}`.

- `parseOffset(r *http.Request) (int, error)` in `page.go`, taken out of `parsePage`: 400 `invalid_range`, path `offset`, "offset must be 0 or more".
- `Offset int` in `DhcpEventQuery`, `HistoryQuery`, `DNSFindingQuery`, `NotificationQuery`; the store applies it after filter and order. Counts ignore it.
- `logsub.Subscriber.Page(before uint64, offset, limit int)`: skips `offset` lines from the newest.
- Offset above 0 with `before` (notifications: `next`): 400 `invalid_combination`, path `offset`, "offset and before cannot be used together" (notifications: "offset and next …").
- `next` keeps its meaning with an offset. `page.next` of the log stays absent when there is no older line.
- OpenAPI: `$ref` to the `Offset` parameter on the five lists, `offset` and `limit` in their page objects, the 400 codes in the descriptions; `npm run gen:api`.
- Tests, for each list: 5 rows, `limit=2&offset=2` gives rows 3 and 4, total 5, `page.offset` 2, `page.limit` 2; offset 99 gives an empty list and total 5; offset with a filter counts filtered rows; `offset=-1` and `offset=x` answer 400; offset with a cursor answers 400; a cursor alone works as before.

Commit: `api: offsets on events, history, notifications, DNS findings and the log (leg 34)`

## Task 2: `pagedList`, `ListPage`, Revisions

Files: create `web/src/lib/paged.svelte.ts`, `web/src/lib/paged.test.ts` (with a small harness component), `web/src/lib/components/NewRows.svelte`; change `ListPage.svelte`, `routes/operations/revisions/+page.svelte` and its test.

Produces, for tasks 3 and 4:

```ts
export type PageAnswer<T> = { rows: T[]; total: number; problem: Problem | null };
export function pagedList<T>(o: {
	names: () => string[];           // the filters kept in the address
	keep?: string[];                 // other parameters of the address to leave alone, e.g. 'from'
	load: (q: ListQuery) => Promise<PageAnswer<T>>;
	live?: { id: (row: T) => string; newer: (a: T, b: T) => number; max?: number }; // sort order, newest first; max caps the total
}): {
	readonly query: ListQuery; readonly rows: T[]; readonly total: number; readonly problem: Problem | null;
	readonly read: boolean;          // one answer has arrived
	readonly fresh: number;          // new rows not shown, on a later page
	go(filters: Record<string, string>, offset: number, limit: number, replace?: boolean): void;
	page(offset: number): void;      // for Pager onpage
	size(limit: number): void;       // for Pager onsize: back to offset 0
	reload(): void;                  // reads the page shown again
	update(f: (rows: T[]) => T[]): void;
	arrived(row: T): void;
	resync(): void;
};
```

- Called while a component is set up. It takes over the `$effect`, `seq` and `go` of `ListPage`, with the same behaviour: `load` runs inside the effect, so what it reads before its first `await` makes the list load again.
- `arrived` at offset 0: a known id is ignored; else the row is put in by `newer`, the rows are cut to `limit`, the total grows by 1 (up to `max`). At a later offset: `fresh` grows by 1 per new id. While a read is under way the rows are held and put in after the answer, those already in it ignored.
- `resync` at offset 0 is `reload`. At a later offset it calls `load` with offset 0 and limit 1 and the same filters, and sets `fresh` to `max(0, that total - total)`; it changes no row.
- `fresh` goes back to 0 whenever a page is read.
- `NewRows.svelte` (`{ count, onshow }`): nothing at 0, else `<p role="status">{count} new <button>Go to the newest</button></p>`.
- `ListPage` uses `pagedList`; its props and its tests stay as they are.
- Revisions becomes a `ListPage`: title "Revisions", noun "revisions", one text filter `q` "Id, cause or summary", columns Id (first 8 characters, mono), Cause, Summary, Created.
- Tests: the review focus points 1 to 4 on the helper; insert, cut, total, `max`; `fresh` and `resync`; a late answer dropped; a failed read keeps the rows; Revisions asks for `limit=25&offset=0` and pages.

Commit: `web: one helper for paged lists; Revisions has pages (leg 34)`

## Task 3: Lifecycle, Comments, History, DNS findings

Files: `routes/monitoring/lifecycle/+page.svelte`, `lib/stores/lifecycle.ts`; `routes/config/comments/+page.svelte`; `lib/components/HistoryList.svelte`; `routes/monitoring/dns/+page.svelte`, `lib/stores/dns.ts`; `lib/components/HostDns.svelte`; their tests.

- Each uses `pagedList` and `Pager` below the table; "Load more" and "More" go, with the store code only they used.
- Filter inputs are filled from the address and follow it (Back), but an answer to the page's own change never overwrites what is being typed.
- **Lifecycle:** names `state`, `q`. Tabs go to offset 0; the search waits 250 ms and replaces the history entry. `load` sets `counts`. Track, Untrack and the `lifecycle` event call `reload()`. A `state` in the address that is not one of the four counts as All.
- **Comments:** name `q`, 250 ms as above, sent to the API. Every write calls `reload()`. A queued PATCH step whose comment is not on the page: `GET /v1/comments/{id}`; found: shown as the first row, in edit; 404: the form of today (`stepMissing`).
- **History:** names `by`, `cause`, `since`, `until`, and `q` when there is no entity; `since` and `until` are kept in the address as `YYYY-MM-DD` and turned into times as today. `keep: ['from']` on an entity. Gaps and `backfilling` are taken from every answer. Open rows and restore results stay by id.
- **DNS:** names `kind`, `zone`, `open`; `open` is in the address only as `open=false`. The `dns` event, and a removal, read the status and the page shown again. `findings`, `nextCursor`, `loadFindings`, `loadMore`, `currentFilter` leave the store.
- **HostDns:** `offset` and `limit` as local state (as `SpaceDefinitions.svelte`), both back to the start when `hostId` changes; the line "N findings" goes, the pager says it. No pager while the total is 0.
- Tests: for each, page 2 asks for the right offset with the filters, a filter goes back to offset 0, the address fills the inputs; those named above.

Commit: `web: pages for Lifecycle, Comments, History and DNS findings (leg 34)`

## Task 4: the live lists: events, log, notifications

Files: `lib/stores/events.ts`, `lib/stores/drift.ts`, `lib/stores/notifications.ts`; `routes/monitoring/events/+page.svelte`, `log/+page.svelte`, `notifications/+page.svelte`; their tests.

- Each uses `pagedList` with `live`, `NewRows` above the table, `Pager` below it.
- **Events:** the store keeps `eventTypes`, `ddns` (and its functions), `eventsDropped`, `matches` (exported), and gets `onEvent(f)` and `onEventsResync(f)`, both returning the function that stops them. `drift.ts` calls one `resyncEvents()` where it called `reloadEvents` and `refetchEvents`. The rows, the cursor and `gapNotice` leave the store. Address: `type` (comma list; unknown ones dropped), `ip`, `mac`. Order: time, then `seq`, newest first. `eventsDropped` goes back to 0 when the page is opened.
- **Log:** `live` by `seq`, `max: 1000`. Pause and Resume stay on page 1; lines held while paused are put in on Resume. "Older" and "Newest" go. `onOpen` calls `resync()`.
- **Notifications:** the page has its own rows; the store keeps the list the bell uses, `unread` and the listeners. `markRead` takes the notification, so `unread` is right for one the store does not hold; after it and after `markAllRead` the page updates its own rows. `onNotification` calls `arrived`, `onOpen` calls `resync`. `loadAllNotifications`, `loadMoreNotifications` and `notificationsNext` go.
- Tests: a live row on page 1 is added and the page keeps its size; on page 2 the rows stay and "1 new" shows, its button goes to page 1; a row the filter does not match changes nothing; a reopened stream reads page 1 again; pause and resume; mark read lowers `unread` by one; the `ddns` tests stay.

Commit: `web: pages for DHCP events, the live log and notifications (leg 34)`

## Task 5: end to end

Files: create `web/e2e/pages.spec.ts` on the pattern of `web/e2e/deployments.spec.ts`; adjust specs that used what went away.

- Per page 10 on a list with more than 10 rows: Next, the address, reload keeps the page, Back returns, a filter starts at page 1.
- Every page of ruling 3 with a menu entry opens and shows a pager, with no "Load more", "Older" or "Newest" button.

Commit: `e2e: every long list has pages (leg 34)`

## Close

`scripts/gate.sh` green, all e2e; a sonnet review of the whole branch; PR, merge, deploy with `mooring-deploy`; records and checkpoint.
