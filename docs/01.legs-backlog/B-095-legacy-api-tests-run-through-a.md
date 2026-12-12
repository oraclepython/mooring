# B-095: Legacy API tests run through a name→id path translation

- **Status:** open
- **Area:** Process
- **Timeline group:** N6
- **Source:** leg-13b §6 (Task 4)

`fixture.do` translates name paths for ~230 older tests; it could hide a regression. Move them to explicit ids over time.
