# A rename leaves the DNS hostname alone

- **Delivered:** renaming a reservation changes the name only; the DNS hostname no longer follows it (decision res-1, replaces 24-1). It still defaults to the name on create, and `null` still sets it to the name; the form's hint says so
- **State:** merged and deployed on ns10: ✅ done 2026-12-23 (issue #198, PR #199, ns10 5864a6f; no migration, compose or env change)
- **Backlog:** — (reported by Dan, 2026-12-23)
