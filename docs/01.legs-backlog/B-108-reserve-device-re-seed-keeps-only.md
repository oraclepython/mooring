# B-108: Reserve device: re-seed keeps only name and MAC

- **Status:** done 2026-12-21 (leg 22a, PR #131)
- **Area:** Client and UI
- **Timeline group:** N8
- **Source:** leg-9b §6

On `/reservations/new?lease=…`, changing the picked address re-keys the form; fields other than name and MAC typed before the pick are lost. Pass the address into the form instead of re-keying.
