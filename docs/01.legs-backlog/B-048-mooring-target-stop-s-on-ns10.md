# B-048: `MOORING_TARGET_STOP_S` on ns10 is 2; cleaner fix is `init: true`

- **Status:** parked
- **Area:** Deploy and ops
- **Timeline group:** Parked minors
- **Source:** leg-08b §6; session 2026-11-29

dhcpd ignores SIGTERM, so each restart costs Docker's stop timeout (about 10 s) unless the variable is set; Dan set 2 on 2026-11-29. Cleaner: `init: true` on the isc-dhcpd container so dhcpd handles SIGTERM. Needs Dan's go on ns10.
