# Leg 28: deployment details — notes

Status: design and [plan](../plans/leg-28-deployment-details.md) approved by Dan 2026-12-24; ✅ done 2026-12-24, on ns10 7fe8370. Item: N16 (B-201). Design: [`2026-12-24-deployment-details-design.md`](2026-12-24-deployment-details-design.md).

## 1. Findings (main ac75cad and ns10, read-only, counts only, 2026-12-24)

| Finding | Consequence |
| --- | --- |
| For 137 of 142 deployments the installed file is byte for byte the backup of the next one, or the live file | The exact file can nearly always be shown |
| Changed lines against the one before: median 4, at most 55; against the live file: median 325, at most 864 | "What it changed" opens first |
| The page offers Restore for every status; the API accepts only applied ones | Disabled with the reason |
| `DiffView` shows 3 lines of context and no line numbers; the API's diff is text | New answer with numbered lines, new viewer; the draft's diff pages stay as they are |
| The list keeps page and filter in its address | The path can bring them back |

## 2. Rulings (Claude's calls, open to Dan's correction)

1. The file before is the deployment's own backup, not the previous row's file.
2. Green and red in the second view are what a restore would do, since Restore is on the same page.
3. Older and newer follow the whole list, not the filter.
4. The Deployments list and the page stay under Operations only (one screen, one menu).
5. In a block of changes the removed lines come first, as in git, although the API's script puts the added ones first. A pair is marked only when both lines begin with the same word; the mark grows to whole words.
6. A broken live file (a string left open) is masked by a wider rule: every word after a `secret` up to the `;`. Every key Mooring knows is masked in both routes, with or without the keyword.
7. Older and newer are no links while a restore runs or its answer is lost: another deployment starts afresh and would offer Restore again.

## 3. Results

- Checks: gate green (901 API tests), 45 of 45 end to end. The first end-to-end run found that a long line widened the whole page: `.shell` had no width limit, so the draft diff page had it too.
- The review (sonnet) found two important faults, both fixed before the merge: a key shown from a broken live file with a comment between `secret` and its value; the live file's path in a 503.
- `internal/api`'s tests outgrew Go's 10 minutes; `scripts/gate.sh` allows 30. `TestRearmRefreshesLast` failed once on a busy machine (#241, PR #242, test only).
- Go skills (Dan): `use-modern-go` on the added lines, `golang-performance` on the line difference: 5,000 lines from 102 MB to 4 MB, the same script.
- ns10, 2026-12-24 23:42Z: all 142 files exact; the page's counts equal `diff --minimal` on the server for all that can be compared (before 132, live 137, the key's line masked on both sides); 448 secret lines, all masked. dhcpd not restarted, no drift.

## 4. Notes for later legs

- jsdom has no layout: what scrolls or wraps needs a browser test, or a look (vite with mocked answers).
- `deploy.Secrets` is what keeps keys out of any whole file that is shown; a new form of `secret` in the grammar needs a case in `TestSecretsHardCases`.
