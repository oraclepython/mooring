# B-134: Follower edges

- **Status:** done in leg-21c (PR #147, 2026-12-22); the stall skip of the real-Docker test accepted
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b1 reviews

A Docker die arriving after the 5 s wait reports the death twice (inspect-built and streamed, different ids); the real-Docker test skips on a daemon stall (logged).
