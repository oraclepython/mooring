package dhcpevent

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Cursor remembers where the helper stopped reading dhcpd's container, so a
// restart resumes without losing or repeating lines.
type Cursor struct {
	ContainerID string    `json:"container_id"`
	LogTime     time.Time `json:"log_time"`   // Docker timestamp of the last log line read
	LogHash     string    `json:"log_hash"`   // first 16 hex of sha256 of that line's message
	EventTime   time.Time `json:"event_time"` // time of the last Docker event read
}

// ErrCursorCorrupt marks a cursor file that is not valid JSON.
var ErrCursorCorrupt = errors.New("cursor damaged")

// LoadCursor reads the cursor at path. A missing file gives ok=false and no
// error; unreadable JSON is ErrCursorCorrupt.
func LoadCursor(path string) (c Cursor, ok bool, err error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Cursor{}, false, nil
	}
	if err != nil {
		return Cursor{}, false, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return Cursor{}, false, fmt.Errorf("%w: %v", ErrCursorCorrupt, err)
	}
	return c, true, nil
}

// SaveCursor writes the cursor atomically with mode 0600.
func SaveCursor(path string, c Cursor) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, b)
}

// writeFileAtomic writes data to path (mode 0600) through a temporary file
// in the same directory: write, fsync, rename, fsync the directory.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after a successful rename
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
