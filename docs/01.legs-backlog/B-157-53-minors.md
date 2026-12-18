# B-157: #53 minors

- **Status:** done in leg-18b
- **Area:** Process
- **Timeline group:** N4
- **Source:** fix #53 review

`TestPlan` rows 3, 4, 9, 19, 20, 22, 23 mix `in-addr.arpa` PTR names into the `wired.example.` zone and now run with `Zone: "."`; give them the reverse zone. The sonnet implementer did not watch `TestRemoveJobRefusesGlue` fail first.
