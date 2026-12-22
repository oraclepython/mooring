# B-143: Gate and subscriber edges

- **Status:** open (done but for slow SSE clients evicted by live event volume, left for 21d; leg 20 and 21c, PR #147; the OnDeployEnd order accepted)
- **Area:** Deploy and ops
- **Timeline group:** N5
- **Source:** leg-15b2 reviews

Replay basis taken at the first line, not the dial; `LastDeployment` loads the whole deployments table per check; no overall bound on a check; SSE `dhcpd` not sent when only `loaded_at` changes; live `dhcp-event` volume can evict slow SSE clients; gate OnDeployEnd hook runs before the drift check's (self-corrects).
