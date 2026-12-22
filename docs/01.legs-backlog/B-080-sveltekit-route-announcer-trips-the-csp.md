# B-080: SvelteKit route announcer trips the CSP

- **Status:** done 2026-12-21 (leg 22c, PR #139)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-10b §6

`div#svelte-announcer` has a static `style` attribute in Kit's root component; one CSP console message per load (hidden by theme.css). Option: `style-src 'self' 'unsafe-hashes' 'sha256-…'` for that fixed value.
