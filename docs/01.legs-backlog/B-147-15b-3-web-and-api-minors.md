# B-147: 15b-3 web and API minors

- **Status:** done in leg-21d (PR #150, 2026-12-22); web parts in legs 22a and 22c
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b3 reviews

`refreshDrift` has no stale-response guard; the events store keeps growing after the page is left; the DDNS band counts live events only, so failures during a reconnect never reach it; the ranges panel flashes "loading" and loses focus on refresh; a restart is audited and gated as a deployment (reason `deploying`); events-page Reload uses unapplied form fields; `gapNotice` placed between the `ddns` comment and `ddns`; the gap check misses a full page whose oldest equals the newest held row.
