# B-002: Parse every statement after custom option definitions

- **Status:** done in leg-12 (verified; no fix, leg-12 §7.2)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-07a §6

In 7a only class match expressions are parsed after the model's option definitions; a statement whose expression names a custom option is likely refused at the write (untested). 7b decision 2 covers body statements and functions, not this; check once 7b results are written.
