package dhcpgate

import "time"

// SetCheckTimeout shortens the bound of one gate evaluation for a test.
func SetCheckTimeout(d time.Duration) (restore func()) {
	old := checkTimeout
	checkTimeout = d
	return func() { checkTimeout = old }
}
