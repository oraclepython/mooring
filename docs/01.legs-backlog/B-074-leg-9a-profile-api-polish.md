# B-074: Leg 9a profile API polish

- **Status:** parked
- **Area:** API
- **Timeline group:** Parked minors
- **Source:** leg-09a §6

NewServer→writeTable wiring has no direct test; profile `Pattern` prefix unchecked; ns10 Views discard the (already validated) `canonKey` error; ns10 duplicates the strict `invalid_body` decoder (cannot import api); `GET /v1/profile/subnets` builds then deletes `subnet`; profile read non-200 maps only 400/404.
