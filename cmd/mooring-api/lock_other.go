//go:build !unix

package main

import "os"

// lockDataDir is a no-op where flock does not exist; Mooring runs on Linux.
func lockDataDir(string) (*os.File, error) { return nil, nil }
