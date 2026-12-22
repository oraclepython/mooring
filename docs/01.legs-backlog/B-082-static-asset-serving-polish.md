# B-082: Static asset serving polish

- **Status:** done 2026-12-21 (leg 22c, PR #139)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-10b review M6

Missing asset paths get index.html (200) instead of 404; `_app/immutable/*` without long-lived cache headers.
