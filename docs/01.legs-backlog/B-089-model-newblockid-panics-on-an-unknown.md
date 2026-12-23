# B-089: `model.NewBlockID` panics on an unknown kind

- **Status:** dropped (Dan, 2026-12-23: unreachable, the kind is validated first)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-13a §7.6

Unreachable today (`parseBlock` validates the kind first); return an error if a caller ever passes user input unchecked.
