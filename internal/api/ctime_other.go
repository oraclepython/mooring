//go:build !linux

package api

import (
	"os"
	"time"
)

// fileChangedAt falls back to the modification time where ctime is not read.
func fileChangedAt(path string) (time.Time, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	return fi.ModTime(), nil
}
