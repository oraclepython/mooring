# B-179: Two end-to-end failures (#96, #97)

- **Status:** done (PRs #106, #107; #97 on ns10 2026-12-18)
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-17e e2e run (2026-12-18); both also fail on main a7c9603

[#96](https://github.com/oraclepython/mooring/issues/96): `TestEndToEndDeploy` step 1 expects only docker.sock, helper-run and helper-status on the helper and fails on the `helper-state` volume. [#97](https://github.com/oraclepython/mooring/issues/97): `TestLeasesEndToEnd/stopped_and_hand_edit` gets no `L-edited-while-stopped` within 30 s after dhcpd restarts; may be a silent failure in the leases service (Dan's silent-failure rule). Each on its own branch from main.
