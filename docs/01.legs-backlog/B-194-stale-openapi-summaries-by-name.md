# B-194: OpenAPI summaries still say "by name"

- **Status:** done in leg-25 (PR #220)
- **Area:** API
- **Timeline group:** N9
- **Source:** housekeeping, 2026-12-23 (PR #184)

In `internal/api/openapi.json` the summaries of `GET /v1/groups/{id}` ("by id or name") and `GET /v1/zones/{id}` ("by name at any depth") predate entity ids (leg 13b). Correct them, look for others, and run `npm run gen:api` in `web/`.
