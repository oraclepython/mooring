# B-190: A refused helper peer can see a broken pipe

- **Status:** done in leg-25 (PR #215)
- **Area:** Deploy and ops
- **Timeline group:** N9
- **Source:** gate of leg 24, 2026-12-22; issue [#172](https://github.com/oraclepython/mooring/issues/172)

The helper answers a foreign peer and closes before it reads the request, so `helperproto.Call` may fail on its write and never read the
refusal. `TestPeerCredChecked` fails for that reason under load (418 of 3000 runs, 48 at once; alone 0 of 150) and can turn the gate red.
