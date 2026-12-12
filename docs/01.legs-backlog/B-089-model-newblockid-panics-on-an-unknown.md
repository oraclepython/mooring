# B-089: `model.NewBlockID` panics on an unknown kind

- **Status:** open
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-13a §7.6

Unreachable today (`parseBlock` validates the kind first); return an error if a caller ever passes user input unchecked.
