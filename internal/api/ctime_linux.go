//go:build linux

package api

import (
	"os"
	"syscall"
	"time"
)

// fileChangedAt is the inode change time (ctime) of path. Unlike the
// modification time, cp -p and touch cannot set it back.
func fileChangedAt(path string) (time.Time, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return time.Time{}, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fi.ModTime(), nil
	}
	return time.Unix(int64(st.Ctim.Sec), int64(st.Ctim.Nsec)), nil
}
