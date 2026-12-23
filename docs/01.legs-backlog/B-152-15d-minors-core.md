# B-152: 15d minors (core)

- **Status:** done in leg-25 (rest closed, leg-25 decision 9; PR #218)
- **Area:** Deploy and ops
- **Timeline group:** N9
- **Source:** leg-15d reviews

dnsclient: AXFR NOTAUTH maps to ErrTransferRefused, not ErrTSIG; miekg's "bad xfr rcode" text parsed with Sscanf; unsigned AXFR accepted. semantic: unparsable literal ddns-ttl falls back silently; two IPv4 tests. planner: duplicate observed rows give duplicate actions; no negative PTR-label tests. runner: a store error in sweepZone leaves zone LastError empty; gate checked only between jobs; transfer_refused upsert uses the cancellable ctx; history-failure re-upsert error discarded; errNoEffect (unconditional verify) reports update_refused, no retry; host jobs are outside the mass-removal guard; DNSJobDone's rev-mismatch path uses the real clock; thin tests for update_refused, sticky unconditional, host job without desired records.
