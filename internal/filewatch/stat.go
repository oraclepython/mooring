package filewatch

import (
	"io/fs"
	"syscall"
	"time"
)

// Stat is the identity of a file state.
type Stat struct {
	Inode uint64
	Size  int64
	MTime time.Time
}

// StatOf extracts the identity; the inode comes from *syscall.Stat_t when available.
func StatOf(fi fs.FileInfo) Stat {
	s := Stat{Size: fi.Size(), MTime: fi.ModTime()}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		s.Inode = uint64(st.Ino)
	}
	return s
}
