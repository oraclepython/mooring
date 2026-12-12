# B-112: Drift overlap with the draft itself: no way-out hint

- **Status:** done in leg-14b
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** leg-14a final review M5

When a hand edit overlaps a stored draft change, every write is refused with `drift_overlap` (`draft[i]`) but the answer does not say the exits (discard the draft, or edit the file back). Add the hint to the message and the web band.
