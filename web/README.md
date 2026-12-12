# Mooring web UI

SvelteKit (static SPA, `adapter-static`, no SSR) in TypeScript. The build output
`web/build/` is embedded into `mooring-api` (`internal/webui`). Node 24 (`.nvmrc`).

## Workflow

    cd web
    npm ci
    npm run dev        # Vite dev server, /v1 and /api proxied to a local API
    npm run check      # svelte-check
    npm test           # vitest (jsdom)
    npm run build      # -> web/build
    npm run gen:api    # regenerate src/lib/api/schema.d.ts from ../internal/api/openapi.json
    npm run e2e        # Playwright

`schema.d.ts` is generated and committed; the gate fails if it drifts from
`internal/api/openapi.json` (run `npm run gen:api` and commit).

SvelteKit 3 reads its configuration from `vite.config.ts` (`svelte.config.js` is refused).

## Pointing at a local API

The dev server proxies `/v1` and `/api` to `$MOORING_DEV_API`, default
`https://127.0.0.1:18443` (self-signed TLS accepted). The proxy sets `Origin`
to the target so the API's origin check passes. Example:

    MOORING_DEV_API=https://127.0.0.1:8443 npm run dev

## Embedding in a local Go build

`scripts/webui.sh` builds and copies `web/build/*` into `internal/webui/dist/`
(gitignored); then `CGO_ENABLED=0 go build ./cmd/mooring-api`.
