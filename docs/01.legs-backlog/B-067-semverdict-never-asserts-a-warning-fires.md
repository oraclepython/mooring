# B-067: `semVerdict` never asserts a Warning fires

- **Status:** done in leg-12 (`semWarn` two-way pin)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-07b §6

It counts only Error findings, so a `sem:` accept fixture does not check that its Warning appears.
