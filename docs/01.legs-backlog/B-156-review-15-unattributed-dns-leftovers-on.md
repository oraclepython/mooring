# B-156: Review 15 unattributed DNS leftovers on ns10

- **Status:** done (2026-12-12, Dan: all 14 remaining removed through `POST /v1/dns/findings/{id}/remove`; the `xboxswired` PTR was already gone; a full sweep then showed 0 open findings)
- **Area:** ns10
- **Timeline group:** —
- **Source:** session 2026-12-11

Seen once AXFR worked (2026-12-11): wired A dcasus .30.2, dcasusz790e .30.35, dcfiretvcube4k .30.4; PTR 30.168.192 .22/.31 → dcdell, .25 → xboxswired (old address), .35 → dcasus, .37 → dcfiretvcube4k; wifi A adcfiretvhd11, dcevolveip, eaciphone16promax, qingdaodevice2, watch, xboxwifi; PTR 40.168.192 .46 → unknowndevice2. All `removable`. Dan decides per record (Remove in the DNS page).
