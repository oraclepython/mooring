# B-051: DDNS feedback is pull only

- **Status:** done in leg-15b3
- **Area:** Deploy and ops
- **Timeline group:** —
- **Source:** leg-08c §2, §6

`GET /v1/ddns` and `ddns_failures` on the latest applied deployment; no push alerting. A client or a later leg can poll.
