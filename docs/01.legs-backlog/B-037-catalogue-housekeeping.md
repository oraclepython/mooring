# B-037: Catalogue housekeeping

- **Status:** parked
- **Area:** Conf and semantics
- **Timeline group:** Parked minors
- **Source:** leg-02 §8

`BlockScope` keeps its own header-to-scope map apart from the catalogue (two places to edit for a new block type); `SetTestTable` swaps the global registry, so catalogue tests must not use `t.Parallel()`.
