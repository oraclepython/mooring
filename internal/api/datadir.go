package api

import (
	"fmt"
	"os"
)

// CheckDataDir proves dir is writable by creating and removing a temporary
// file in it. A directory that is not writable is an error naming it; a
// directory open to group or others is a warning, since it holds the
// database and the TLS key.
func CheckDataDir(dir string) (warnings []string, err error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("data dir %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("data dir %s: not a directory", dir)
	}
	f, err := os.CreateTemp(dir, ".mooring-write-check-*")
	if err != nil {
		return nil, fmt.Errorf("data dir %s is not writable: %w", dir, err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return nil, fmt.Errorf("data dir %s is not writable: %w", dir, err)
	}
	if err := os.Remove(name); err != nil {
		return nil, fmt.Errorf("data dir %s is not writable: %w", dir, err)
	}
	if perm := info.Mode().Perm(); perm&0o077 != 0 {
		warnings = append(warnings, fmt.Sprintf("data dir %s has mode %04o; it should be 700", dir, perm))
	}
	return warnings, nil
}
