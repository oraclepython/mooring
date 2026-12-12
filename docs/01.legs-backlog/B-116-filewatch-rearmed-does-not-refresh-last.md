# B-116: filewatch: `Rearmed` does not refresh `last`

- **Status:** done in leg-15b3
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** leg-14a T1 minor

After a re-arm the next poll tick may call `Changed` once more (harmless: the check is idempotent).
