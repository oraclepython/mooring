# B-034: `ddns-txt` DNS test and the import decision

- **Status:** parked (open question)
- **Area:** Conf and semantics
- **Timeline group:** Parked minors
- **Source:** leg-02 §7.1; leg-05a §3.2; leg-06a §1.5, §7; leg-08c §5

ns10's 34 `ddns-txt = "…";` lines do nothing. Dan: test in local containers (dhcpd plus throwaway DNS, a reserved host with and without the line) before choosing (a) remove by hand, (b) import accepts and drops them, (c) carry through. Scheduled first for leg 6, then moved to leg 8. **No leg note records that the test ran.** Today they stay `Verbatim`, listed as a warning on import; a hand edit of one is drift (8c). Open question for Dan.
