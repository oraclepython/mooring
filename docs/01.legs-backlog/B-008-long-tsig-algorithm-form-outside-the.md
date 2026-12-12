# B-008: Long TSIG algorithm form outside the OpenAPI enum

- **Status:** done in leg-12 (documented as read-back only)
- **Area:** API
- **Timeline group:** —
- **Source:** leg-06b §6

`hmac-md5.sig-alg.reg.int` is accepted by L3 (D9) but not in the enum; key `secret` is write-only yet read back as `"[REDACTED]"` (documented).
