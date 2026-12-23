# B-187: A client name with a newline can forge dhcpd log lines

- **Status:** done (PR #182, 2026-12-23)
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

**Dan, 2026-12-23:** "do not accept a newline in the client name." dhcpd reads the name before Mooring sees anything, so the refusal has to stand in
`dhcpd.conf`. Claude's proposal, not approved yet: a guard such as
`if option host-name ~= "[\n\r]" or option fqdn.hostname ~= "[\n\r]" { ddns-updates off; }`, so that such a name never reaches a DDNS line; the client
still gets its address. The pinned dhcpd accepts the syntax (`dhcpd -t`: rc 0); that it stops the forged line is still to be shown with a
real client.

**Built 2026-12-23 (PR #182, ns10 5242d97; Dan: "yes").** Probed with dhcpd 4.4.3-P1 and a client sending raw options. This corrects the text above:

- Success lines are forged too ("Added new forward map from …"), not only failures. `ddns-hostname` alone is not enough: with `client-updates`
  allowed, a client that asks for its own update has its whole name logged ("Added reverse map from … to …").
- The first proposal has two holes: a line break in the domain part of the fqdn option, and a `ddns-updates on` in a subnet, which overrides
  an `if` in the global scope. What held in every probe is a class (classes run after subnets and pools):
  `class "line-break-name" { match if option host-name ~= "[\n\r]" or option fqdn.fqdn ~= "[\n\r]"; ddns-updates off; }`
- `S-ddns-client-name` (warning, one per file) says where a client's name can reach the log unguarded and gives that class. `Effective` leaves
  the guard's `ddns-updates off` out; else every reservation would read as DDNS off and its records would vanish from Mooring's view.

ns10 has no such warning: it denies `client-updates` and names its reservations and pools itself. Adding the class there is Dan's choice
(it restarts dhcpd). Limit: a `ddns-hostname` set only in a class or an `if` counts as naming (B-191).
