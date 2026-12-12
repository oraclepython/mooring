# B-090: Entity ids in the API (leg 13b)

- **Status:** done in leg-13b (ns10 af813f6, 2026-12-05; 13c marker deployment done)
- **Area:** Client and UI
- **Timeline group:** —
- **Source:** entity-ids design §5.5, §7; leg-13a §6

`POST /v1/ids`, id paths, create with id (409 `id_taken` across kinds), references by id + rename cascade, profile re-key, `W-id-*`/`Identities` on answers, `reserved_comment`.
