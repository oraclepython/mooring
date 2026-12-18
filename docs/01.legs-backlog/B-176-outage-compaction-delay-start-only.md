# B-176: Outage compaction delays deletion, runs at start only

- **Status:** done in leg-18b
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** leg-18a final review M4

`OutageCompact` merges old closed outages per UTC month (fail-safe: only adds unwatched time) but can delay a deletion by up to a month of old outages, and it runs only in the start-time retention (`pruneAll`), so growth between restarts is not bounded. Consider a periodic run and a finer merge (e.g. merge only gaps shorter than a day).
