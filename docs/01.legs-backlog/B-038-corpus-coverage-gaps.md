# B-038: Corpus coverage gaps

- **Status:** parked
- **Area:** Conf and semantics
- **Timeline group:** Parked minors
- **Source:** leg-02 §8; leg-03 §5; leg-04 §4

One Sample per entry, so scope-specific argument forms are unit-tested only; 32-bit overflow for `L`/`l` formats not corpus-exercised (and expression numbers above 2^31 are accepted, then wrap in dhcpd's atoi: leg-07b §7.8); a reject fixture proves refusal, not that the intended check fired.
