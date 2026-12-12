# B-129: `wrong_kind` / `read_only` codes are mixed

- **Status:** open
- **Area:** API
- **Timeline group:** N7
- **Source:** leg-15a reviews

`wrong_kind` is 400 for an id of another kind but 422 for the `ddns_hostname` refusals; a non-single-text `ddns-hostname` is called "set by expression"; a number/array `ddns_hostname` gives a generic decode 400, untested.
