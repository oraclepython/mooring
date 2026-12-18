package api

import (
	"os"
	"testing"
)

// TestMain keeps the package's tests on their /v1 paths (leg 17e retired /v1).
func TestMain(m *testing.M) {
	legacyV1Tests = true
	os.Exit(m.Run())
}
