# Reserve a device from its lease (web)

Status: Dan's request and choice, 2026-12-05. Web only; no API change.

## Intent

Dan wants to turn a device that holds a dynamic lease into a reservation without retyping it. On ns10 every active lease is inside a pool range, and the ns10 profile (C2) refuses a reservation there, so the reservation takes an address from the subnet's reservation range, not the leased one.

## Decided (Dan)

- **Reserve device**: the MAC address is filled in from the lease; Dan picks **any free address of the reservation range**.
- Considered and not taken: reserving the leased IP itself (refused by C2 while it is inside a pool); offering both.

## Claude's calls

- The button sits on each row of the subnet page's active-leases table ("Reserve device"); a leased grid cell already selects that row.
- It opens `/reservations/new?parent=<subnet id>&lease=<lease id>`; the page reads the lease (`GET /v1/leases/{id}`) and fills: MAC from `hardware` (`ethernet <mac>` → the MAC field; another hardware type → the hardware type/address fields), name from `client_hostname` when the lease has one (otherwise empty, to be typed), parent = the subnet. The client id is not filled (reservations match on the MAC); the lease's address and uid are shown above the form for reference.
- The fixed address is a picker of the subnet's free reservation-range addresses, from the draft grid: cells `unassigned` with flags `clickable` and `reservation-range`; when the subnet has no reservation range, every `clickable` cell. The first free address is chosen by default; the field stays editable. No free address → a message and an empty field.
- The device keeps its current lease until it renews; it then gets the reserved address once the reservation is deployed.
