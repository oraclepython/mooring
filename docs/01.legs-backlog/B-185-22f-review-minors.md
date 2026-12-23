# B-185: Leg 22f review minors (blocks editor)

- **Status:** done in leg-25 (PRs #216, #220)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg 22f slice review and task reports (2026-12-22)

- A queued nested block names its branch by position. The Blocks tab refuses changes that would re-aim it (ruling 22-37), but moving
  steps on the Batch page, or a draft changed by somebody else before staging, can still put it into another branch; only Test batch
  and the diff show that. A fix would check the branch's text at staging, or name the branch by something other than its position.
- Blocks with the same header have buttons with the same accessible names.
- Removing a whole branch in the form does not move the focus.
- After a refused write, an error can stand at the wrong line when lines were moved while the answer was on its way.
