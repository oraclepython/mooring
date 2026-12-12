# B-071: Expression node cap skips the text form

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg-07b §7.8

`exprjson.Decode` caps JSON trees only; `{"text": …}` is bounded by the body limit. Cost only.
