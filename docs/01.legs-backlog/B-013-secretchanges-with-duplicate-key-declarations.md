# B-013: `SecretChanges` with duplicate key declarations

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg-07a §6

An imported file may declare one key name several times; a reorder or delete can report the change on the wrong declaration (paths only, never values).
