# B-189: Reserving an address outside every subnet answers 500

- **Status:** open
- **Area:** ns10
- **Timeline group:** N9
- **Source:** leg 24 task 3, 2026-12-22; issue [#171](https://github.com/oraclepython/mooring/issues/171)

With the ns10 profile, a reservation whose fixed address is in no declared subnet answers a bare 500: the C2 check passes on
`semantic.ErrNotPlaced` (`effList`). Same class as #15. dhcpd accepts such a host and never serves it, silently, so **Dan chooses**: refuse
with a 422 naming the address (Claude's suggestion), or accept with a warning.
