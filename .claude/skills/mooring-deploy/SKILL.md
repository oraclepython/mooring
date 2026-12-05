---
name: mooring-deploy
description: Use for any Mooring build, delivery, install, upgrade, deployment, rollback, drift/reconcile or uninstall on ns10 — finds the right section of deploy/README.md and enforces Dan's go before anything touches ns10.
---

# Mooring deploy index

`deploy/README.md` (≈690 lines) is the source of truth. Read only the
section the action needs: `sed -n '<from>,<to>p' deploy/README.md`, using
the line ranges below. Re-check them with
`grep -n '^## \|^### ' deploy/README.md` if the README changed.

## Hard gate

Anything that touches ns10 — delivering images, `docker compose` there,
creating a token, importing, deploying, restoring, reconciling, upgrading,
uninstalling — needs **Dan's explicit go for that step, in this
conversation**. Approval of a leg, a merge or an earlier step does not carry
over. Ask: "Go for <step> on ns10?" and wait. Building on the laptop needs
no go.

Never read `template/` and never print the TSIG secret or API tokens: the
README's commands keep them in files and `.env`; keep it that way.

## Where to look

| Action | Section | Lines (approx.) | Go needed |
| --- | --- | --- | --- |
| What runs, what it can touch, stop order | §1 | 9–41 | — (read-only) |
| Build images on the laptop | §2 | 42–49 | no |
| Deliver images to ns10 (no registry; compare IDs) | §3 | 50–57 | yes |
| First install on ns10 | §4 | 58–119 | yes |
| Create an API token | §5 | 120–134 | yes |
| Calling the API (curl shape) | §6 | 135–147 | — |
| First import of the live config | §7 | 148–182 | yes |
| Deploy a change (normal path), backups | §8 | 183–373 | yes, per deployment |
| Roll back to an earlier deployment | §8a | 374–401 | yes |
| Drift check and reconcile | §8b | 402–470 | yes, per reconcile |
| Manual install when the helper is down | §9 | 471–544 | yes, per install |
| Upgrade from leg 8b | §10 | 545–593 | yes, each step |
| Upgrade from leg 8a | §10a | 594–657 | yes, each step |
| Upgrade, other versions | §11 | 658–682 | yes |
| Uninstall | §12 | 683–end | yes |

## Always

- Build: `deploy/build.sh`; record its last six lines (three tags: api,
  helper, leases; then the three image IDs). A dirty tree is refused; don't bypass it without Dan.
- After delivery, the image IDs on ns10 must equal build.sh's lines 4 to 6.
- Host layout: `/dockerdata/<project>/compose.yml` with the data folder
  beneath (memory: dockerdata-layout).
- After any deployment, restore or reconcile: check `GET /v1/deployments`
  and `GET /v1/drift`, and report the outcome to Dan exactly as returned.
