# B-211: Faster API tests

- **Status:** open
- **Area:** Process
- **Timeline group:** Parked minors
- **Source:** Dan, 2026-12-25 ("can those tests be sped up?")

The 1029 tests of `internal/api` need about 38 minutes of test time in all, 6 to 7 minutes in six parallel parts: most of the gate. Idea, not measured yet: each test makes its own database, with every migration; a copy of a ready one may be much cheaper. Measure first. No test may be dropped or weakened.

The end-to-end tests are split into six even groups by a script outside the repository since leg 33; the script could move to `scripts/`.
