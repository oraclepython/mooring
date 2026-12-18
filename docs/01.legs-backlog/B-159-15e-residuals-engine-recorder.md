# B-159: 15e residuals (engine, recorder)

- **Status:** done in leg-18b
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** leg-15e final review M7–M9, task reviews

Engine can run one pass before `StartWatch` records the mooring-down outage (start race, fail-safe); effect uses `time.Now()` while the engine uses `s.clock()`; a pass cancelled at shutdown can raise `lifecycle-delete-failed`; an ACK is lost (WARN) when the applied model is unreadable; `ip-mac-mismatch` repeats on every renewal; host watch matches by IP only; staged deletion retry lost on restart; ETag race reported as failed; one removed host fails the batch; sts/hosts paired by index; daily limit on failure notices hides a second failure.

Leg 18a (2026-12-17) fixed the deletion-path part: start race, clock, shutdown, lost ACK, staged retry after restart, ETag race, one removed host. Left for 18b: `ip-mac-mismatch` repeats, host watch by IP only, sts/hosts paired by index, daily notice limit hides a second failure.
