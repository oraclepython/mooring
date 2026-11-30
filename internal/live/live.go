// Package live reads the live dhcpd.conf and compares it with a revision's
// rendering. It is shared by the API (GET /v1/live, adopt) and the
// deployment pipeline's drift check, and imports neither.
package live

import (
	"bytes"
	"errors"
	"io"
	"os"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
)

// DefaultMax is the size limit Read applies when max is not above 0.
const DefaultMax int64 = 4 << 20

// ReadError is a live file that could not be read. Why completes the
// sentence "the live file <Path> ..."; neither field ever holds the file's
// content.
type ReadError struct {
	// Path is the live file's path.
	Path string
	// Why is the reason, such as "does not exist".
	Why string
}

// Error is "live: the live file <Path> <Why>".
func (e *ReadError) Error() string { return "live: the live file " + e.Path + " " + e.Why }

// Read reads the live file at path, at most max bytes (DefaultMax when max
// is not above 0). It returns a *ReadError when the file is missing,
// unreadable, larger than max or empty (whitespace only).
func Read(path string, max int64) ([]byte, error) {
	if max <= 0 {
		max = DefaultMax
	}
	fail := func(why string) error { return &ReadError{Path: path, Why: why} }
	f, err := os.Open(path)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, fail("does not exist")
		case errors.Is(err, os.ErrPermission):
			return nil, fail("is not readable (permission denied)")
		}
		return nil, fail("cannot be opened")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, fail("cannot be read")
	}
	if int64(len(b)) > max {
		return nil, fail("is larger than the request body limit")
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, fail("is empty")
	}
	return b, nil
}

// RenderedEqual reports whether live is byte for byte the rendering of m:
// GET /v1/live's rendered_equal, and the deployment drift check when m is
// the last deployed revision.
func RenderedEqual(m *model.Model, live []byte) (bool, error) {
	out, err := render.Render(m)
	if err != nil {
		return false, err
	}
	return bytes.Equal(out, live), nil
}
