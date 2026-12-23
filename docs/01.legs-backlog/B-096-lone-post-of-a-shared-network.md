# B-096: Lone POST of a shared network or failover peer asserted only via batch

- **Status:** dropped (leg-25 decision 9: a lone 201 cannot happen)
- **Area:** API
- **Timeline group:** N9
- **Source:** leg-13b §6 (Task 4)

A lone create is L3-refused (needs a subnet / peer partner), so 201 + Location are only covered inside batches.
