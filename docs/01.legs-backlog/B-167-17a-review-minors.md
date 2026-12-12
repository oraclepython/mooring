# B-167: Leg 17a review minors

- **Status:** promoted to leg-17b
- **Area:** Client and UI
- **Timeline group:** N11
- **Source:** leg-17a review

Take with 17b: `X-Forwarded-Host`/`-Proto` read the first item while `X-Forwarded-For` is read from the right (align on the proxy's own entry); `Location` headers say `/v1/...` to `/api/v1` callers; `listquery` does not cap `limit` at 500 and a size outside the pager's list leaves the select blank; an offset past the total shows "101–40 of 40"; an empty `?subnet=` is a 400 on reservations but no filter on leases; the pools `q` does not match the `10.0.10.0/24` form of `subnet_label`; the proxy helper tests call helpers directly (an end-to-end forged-host test was added in cbea67c).
