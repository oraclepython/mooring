# B-135: Helper health beyond sockets

- **Status:** open
- **Area:** Deploy and ops
- **Timeline group:** N1
- **Source:** leg-15b1 reviews

Healthcheck proves only that both sockets accept: a wedged follower stays healthy, and `restart: unless-stopped` does not restart an unhealthy container. Have the follower stamp its last progress and report staleness (15b-2's API watchdog).
