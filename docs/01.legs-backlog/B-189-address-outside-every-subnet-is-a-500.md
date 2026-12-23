# B-189: Reserving an address outside every subnet answers 500

- **Status:** done (PR #180, 2026-12-23)
- **Area:** ns10
- **Timeline group:** N9
- **Source:** leg 24 task 3, 2026-12-22; issue [#171](https://github.com/oraclepython/mooring/issues/171)

With the ns10 profile, a reservation whose fixed address is in no declared subnet answers a bare 500: the C2 check passes on
`semantic.ErrNotPlaced` (`effList`). Same class as #15. dhcpd accepts such a host and never serves it, silently, so **Dan chooses**: refuse
with a 422 naming the address (Claude's suggestion), or accept with a warning.

**Dan, 2026-12-23:** "Go with A refuse. Mooring should not accept ip addresses outside of the defined pools/subnets." Built so: 422 `S-host-outside`
naming the address and up to eight declared subnets; the reservation form shows it at the address field. Checked against subnets, not pools:
reservations lie outside the dynamic pools. A range outside its subnet and the deletion of a subnet with reservations were refused already.
