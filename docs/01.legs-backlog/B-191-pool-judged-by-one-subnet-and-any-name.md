# B-191: A pool is judged by one subnet and by any name

- **Status:** parked
- **Area:** Conf and semantics
- **Timeline group:** Parked minors
- **Source:** leg 24 (B-126; review finding 2), 2026-12-22

Two limits of `semantic.Effective` for pools; ns10 has neither case.

- A pool of a shared network may have ranges in several subnets (dhcpd accepts it). Only the subnet of the first range is judged.
- A `ddns-hostname` set only in a class or an `if` counts as naming the pool, although other clients get no name. Reporting it would give
  false warnings, since a `Value` does not keep the unconditional value a conditional one replaced.
