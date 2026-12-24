# B-200: A clean-up with the clock far ahead removes every deployment

- **Status:** parked
- **Area:** Deploy and ops
- **Timeline group:** Parked minors
- **Source:** leg 27, review of 27c, 2026-12-24

When the server starts with its clock months or years ahead, every deployment is past the hard limit and the clean-up at start removes them all; the live file and the
preserved copies stay. A clock that is behind is guarded. ns10's clock is synchronised by NTP. Sparing the newest 11 when nobody pressed the button would prevent it, against
Dan's "no minimum" for the hard limit: Dan decides.
