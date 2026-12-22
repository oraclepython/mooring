# B-187: A client name with a newline can forge dhcpd log lines

- **Status:** open
- **Area:** Deploy and ops
- **Timeline group:** N9
- **Source:** leg 21d probe (ruling 21-25, 2026-12-22); issue [#149](https://github.com/oraclepython/mooring/issues/149)

Where dhcpd builds the DDNS name from the client's own host-name (no `ddns-hostname` in scope), a newline in that name splits the
line `Unable to add forward map from …`, so the client can write any whole line into dhcpd's log: a start marker, a DHCPACK. Mooring's
parser takes it as real (wrong `loaded_at`, a gate check, a host that looks seen). DHCP lines are safe: dhcpd replaces such a name itself.
Whether DDNS success lines behave the same was not tested. ns10 names every client itself (leg 15a), so it is believed not exposed;
its live config was not rechecked for this.

The parser cannot tell a forged line from a real one, so **Dan chooses the defence** before anything is built. Claude's suggestion: a
finding (warning) when DDNS is on in a scope with no `ddns-hostname`, so that the config that makes it possible is reported.
