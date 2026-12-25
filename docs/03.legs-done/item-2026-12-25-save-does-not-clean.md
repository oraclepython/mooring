# Saving the retention rules removes nothing

- **Delivered:** saving the deployment retention rules only stores them; what they expire goes at the next automatic clean-up (start, every `audit_prune_hours`, after a deployment or restore) or with Clean up now, and the question before saving says so
- **State:** ✅ done 2026-12-25 (issue #277, PR #278; ns10 e994a19; no migration, `compose.yml` unchanged)
