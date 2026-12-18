# B-153: 15d minors (store, API, web, e2e)

- **Status:** done in leg-18b
- **Area:** Deploy and ops
- **Timeline group:** N4
- **Source:** leg-15d reviews

DNSOwnedSet drops duplicate ids silently; large keep lists could hit SQLite's variable limit (home scale fine); dnsApplied has no timeout; no tests for DNSEvent store error / nil model, probe with draft head ≠ base, actor equality on remove; e2e fake DNS binds 0.0.0.0 (test secret); e2e history assertions don't pin type/value.
