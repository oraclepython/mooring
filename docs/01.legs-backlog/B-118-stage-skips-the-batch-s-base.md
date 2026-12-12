# B-118: Stage skips the batch's base-id check

- **Status:** open
- **Area:** Client and UI
- **Timeline group:** N6
- **Source:** leg-14b T2 minor, final review M6

`POST /v1/draft/batch/check` does not run `checkBaseIDs` (R7-c, the batch's Prepare hook): a POST whose id is already taken in the base passes Stage and is refused only at batch test.
