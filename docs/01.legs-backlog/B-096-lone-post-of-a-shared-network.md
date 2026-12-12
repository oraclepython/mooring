# B-096: Lone POST of a shared network or failover peer asserted only via batch

- **Status:** open
- **Area:** API
- **Timeline group:** N9
- **Source:** leg-13b §6 (Task 4)

A lone create is L3-refused (needs a subnet / peer partner), so 201 + Location are only covered inside batches.
