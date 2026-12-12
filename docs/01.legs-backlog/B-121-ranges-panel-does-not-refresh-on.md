# B-121: Ranges panel does not refresh on drift or draft change

- **Status:** done in leg-15b3
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** leg-14b final review M7

The panel reads its data once; after a drift event or another tab's write it shows old values until reload (Stage then answers 412 via the load-time ETag). Reload it on `drift` events and draft changes.
