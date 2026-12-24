# Leg 28: deployment details — notes

Status: design and [plan](../plans/leg-28-deployment-details.md) approved by Dan 2026-12-24; in progress. Item: N16 (B-201). Design: [`2026-12-24-deployment-details-design.md`](2026-12-24-deployment-details-design.md).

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
