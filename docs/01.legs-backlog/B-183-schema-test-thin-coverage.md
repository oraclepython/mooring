# B-183: Schema test sees many lists empty

- **Status:** done in leg-25 (three lists, the rest closed, decision 11; PR #220)
- **Area:** Client and UI
- **Timeline group:** N9
- **Source:** leg-22c tasks 19b, 19c (2026-12-21)

`TestOpenAPIAnswersMatchSchemas` checks all 82 JSON GET answers, but 58 list properties are empty in every fixture (for example
`/v1/leases/history`, `/v1/notifications`, `/v1/ddns`), so their item schemas are not exercised; `go test -v` lists them. Bare objects
(`detail`, `model`, `result.body`, block expressions) are not looked into. Write answers are checked for one PATCH of six kinds, one
POST, two DELETEs and a batch dry run only. `format`, `minimum`, `maximum`, `minItems`, `maxItems` and `uniqueItems` are ignored.
