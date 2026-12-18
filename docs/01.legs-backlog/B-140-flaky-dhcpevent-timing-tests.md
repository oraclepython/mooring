# B-140: Flaky dhcpevent timing tests

- **Status:** done (PR #105, issue #77, 2026-12-18)
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-15b2 reviews

`TestServerTightAppendLoop` (895/1000 under load) failed once in a gate run (again in leg 15c: 875/1000 with a parallel command); earlier `TestContainerRecreatedGap` (fixed in 15b-2). Make them load-independent.
