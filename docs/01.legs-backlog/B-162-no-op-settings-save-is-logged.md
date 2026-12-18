# B-162: No-op settings save is logged as a change

- **Status:** done in leg-18a
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** ns10 session 2026-12-12

`PATCH /v1/settings/lifecycle` with values equal to the stored ones still bumps the version, writes a `changed` history entry (before = after) and raises `lifecycle-settings-changed`. Skip all three when nothing changed. Seen on ns10 2026-12-12 (00:23:58Z, 00:24:09Z).
