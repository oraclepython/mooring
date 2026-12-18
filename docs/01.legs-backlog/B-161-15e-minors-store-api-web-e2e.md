# B-161: 15e minors (store, API, web, e2e, tests)

- **Status:** done in leg-18b
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** leg-15e task reviews

Store: WatchCreate accepts empty fields; paging/LastWatched test gaps. API: watch PATCH re-validates an unchanged target, Auto kept after retarget; retrack not in one tx; lifecycleViews double-queries and evaluates all hosts per reservation GET; `unread` param lenient; nil-store guards; vacuous engine tests (no control); untrack history reason and M6 timeout untested; `noAutoSeed` test seam in Server. Web: markRead/markAllRead no error handling; bell misses notifications across SSE reconnect and on logout, aria-label hides count; out-of-order guard untested; actionError shared; settings form not live; tablist ARIA, empty th, "1 days"; notifications page no load-more. e2e: Skipf at step 2 skips steps 3–4; effect struct without json tags; loose history check; README "(section 3)".
