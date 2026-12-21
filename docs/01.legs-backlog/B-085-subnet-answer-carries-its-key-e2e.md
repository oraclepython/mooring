# B-085: Subnet answer carries its key; e2e on a reused stack

- **Status:** done 2026-12-21 (leg 22c, PR #139)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-10c review M6

The UI rebuilds the subnet key (`paths.ts`, mirrors `model.SubnetKey`); the Pool answer has `key`, Subnet does not. `reservations.spec` fails on a reused stack (its edit is already applied).
