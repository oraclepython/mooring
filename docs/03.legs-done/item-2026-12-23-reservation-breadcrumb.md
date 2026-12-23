# The reservation breadcrumb returns to where the user started

- **Delivered:** "Reservations" in a reservation's breadcrumb leads back to the list the user started from. Opened from a subnet (Reservations tab, Address map, + Reservation, Reserve device), the breadcrumb is "Subnets › network › Reservations › name" and opens that subnet's Reservations tab; Delete returns there too. The starting subnet is in the URL (`?from=`) and the reservation's tabs keep it. Opened from the overall list, the batch, Lifecycle or a bookmark, it leads to the overall list as before
- **State:** merged and deployed on ns10: ✅ done 2026-12-23 (issue #206, PR #207, ns10 7beab64; no migration, compose or env change)
- **Backlog:** — (reported by Dan, 2026-12-23)
