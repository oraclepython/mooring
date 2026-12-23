# B-178: 17d review minors

- **Status:** done in leg-25 (PR #217)
- **Area:** Deploy and ops
- **Timeline group:** N9
- **Source:** leg-17d whole-branch review (2026-12-18)

A subscriber whose buffer is full of lossy log lines is still dropped by the next normal event (`deploy-step`, `deploy-result`): give normal events headroom (drop a queued log line instead). After a panic during an asynchronous install the result and the operation say `failed` while the deployment row may say `interrupted`: read the row's status back for the result.
