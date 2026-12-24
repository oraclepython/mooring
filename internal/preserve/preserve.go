// Package preserve writes and checks preserved copies of a deployment:
// complete folders on disk that no retention rule touches. A copy is either
// complete and checkable or it is not there.
//
// A copy holds secrets, so no error carries the content of a file.
package preserve

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

//go:embed restore.txt
var restoreText string

const (
	manifestFile = "manifest.json"
	// sumsFile lets sha256sum check a copy by hand.
	sumsFile    = "SHA256SUMS"
	restoreFile = "RESTORE.txt"
	version     = 1
	// tmpPrefix marks a folder being written or removed.
	tmpPrefix = ".tmp-"
)

// Input is what one copy is made of.
type Input struct {
	ID         string // UUID of the copy
	Created    time.Time
	Note       string
	RevisionID string
	Deployment []byte // JSON of the deployment record; nil when the current state has none
	Conf       []byte // the live dhcpd.conf, byte for byte
	LeasesPath string // read at copy time
	Model      []byte // the revision's model JSON
	// RenderedSHA256 and DeploymentID ("" when none) go into the manifest,
	// so a record can be made again from the folder.
	RenderedSHA256 string
	DeploymentID   string
	// Snapshot writes mooring.db.
	Snapshot func(ctx context.Context, path string) error
}

// File is one file of a copy.
type File struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Manifest describes a copy; it is stored in it as manifest.json.
type Manifest struct {
	Version        int       `json:"version"`
	ID             string    `json:"id"`
	Created        time.Time `json:"created"`
	Note           string    `json:"note"`
	RevisionID     string    `json:"revision_id"`
	RenderedSHA256 string    `json:"rendered_sha256"`
	DeploymentID   string    `json:"deployment_id,omitempty"`
	LeasesAbsent   bool      `json:"leases_absent"`
	Files          []File    `json:"files"` // sorted by name, without manifest.json
	// SHA256 is the hash of manifest.json, set by Create and Read.
	SHA256 string `json:"-"`
}

// Size is the sum of the file sizes.
func (m Manifest) Size() int64 {
	var n int64
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

// Create writes the copy dir/<in.ID>, making dir (mode 0700) when missing.
// The copy is built beside it and renamed into place when complete; an
// existing dir/<in.ID> is an error.
func Create(ctx context.Context, dir string, in Input) (_ Manifest, err error) {
	if err := checkID(in.ID); err != nil {
		return Manifest{}, err
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("preserve: %w", err)
		}
	}()
	if err := makeDir(dir); err != nil {
		return Manifest{}, err
	}
	final := filepath.Join(dir, in.ID)
	// A rename would replace an empty folder, so look first.
	switch _, err := os.Lstat(final); {
	case err == nil:
		return Manifest{}, &fs.PathError{Op: "create", Path: final, Err: fs.ErrExist}
	case !errors.Is(err, fs.ErrNotExist):
		return Manifest{}, err
	}
	work := filepath.Join(dir, tmpPrefix+in.ID)
	if err := os.Mkdir(work, 0o700); err != nil {
		return Manifest{}, err
	}
	// built is the folder to remove on failure.
	built := work
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(built))
		}
	}()
	if err := os.Chmod(work, 0o700); err != nil {
		return Manifest{}, err
	}
	m, err := fill(ctx, work, in)
	if err != nil {
		return Manifest{}, err
	}
	if err := syncDir(work); err != nil {
		return Manifest{}, err
	}
	if err := os.Rename(work, final); err != nil {
		return Manifest{}, err
	}
	built = final
	if err := syncDir(dir); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// fill writes the files of a copy into work, the manifest last.
func fill(ctx context.Context, work string, in Input) (Manifest, error) {
	m := Manifest{Version: version, ID: in.ID, Created: in.Created, Note: in.Note, RevisionID: in.RevisionID,
		RenderedSHA256: in.RenderedSHA256, DeploymentID: in.DeploymentID}
	add := func(name string, write func(path string) (File, error)) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		f, err := write(filepath.Join(work, name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		f.Name = name
		m.Files = append(m.Files, f)
		return nil
	}
	data := func(b []byte) func(string) (File, error) {
		return func(path string) (File, error) { return writeNew(path, bytes.NewReader(b)) }
	}

	if in.Deployment != nil {
		if err := add("deployment.json", data(in.Deployment)); err != nil {
			return Manifest{}, err
		}
	}
	if err := add("dhcpd.conf", data(in.Conf)); err != nil {
		return Manifest{}, err
	}
	switch leases, err := os.Open(in.LeasesPath); {
	case errors.Is(err, fs.ErrNotExist):
		m.LeasesAbsent = true
	case err != nil:
		return Manifest{}, err
	default:
		defer leases.Close()
		if err := add("dhcpd.leases", func(path string) (File, error) { return writeNew(path, leases) }); err != nil {
			return Manifest{}, err
		}
	}
	if err := add("model.json", data(in.Model)); err != nil {
		return Manifest{}, err
	}
	if err := add("mooring.db", func(path string) (File, error) {
		if err := in.Snapshot(ctx, path); err != nil {
			return File{}, err
		}
		return seal(path)
	}); err != nil {
		return Manifest{}, err
	}
	if err := add(restoreFile, data([]byte(restoreText))); err != nil {
		return Manifest{}, err
	}

	byName := func(a, b File) int { return strings.Compare(a.Name, b.Name) }
	slices.SortFunc(m.Files, byName)
	var sums bytes.Buffer
	for _, f := range m.Files {
		fmt.Fprintf(&sums, "%s  %s\n", f.SHA256, f.Name)
	}
	if err := add(sumsFile, data(sums.Bytes())); err != nil {
		return Manifest{}, err
	}
	slices.SortFunc(m.Files, byName)
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return Manifest{}, err
	}
	if err := ctx.Err(); err != nil {
		return Manifest{}, err
	}
	written, err := writeNew(filepath.Join(work, manifestFile), bytes.NewReader(b))
	if err != nil {
		return Manifest{}, err
	}
	m.SHA256 = written.SHA256
	return m, nil
}

// Read returns the manifest of the copy dir/<id> without looking at its other
// files.
func Read(dir, id string) (Manifest, error) {
	if err := checkID(id); err != nil {
		return Manifest{}, err
	}
	m, err := readManifest(filepath.Join(dir, id), id)
	if err != nil {
		return Manifest{}, fmt.Errorf("preserve: %w", err)
	}
	return m, nil
}

// List returns the ids of the folders in dir that are named like a copy,
// sorted; a missing dir holds none.
func List(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir) // sorted by name
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("preserve: %w", err)
	}
	var ids []string
	for _, e := range entries {
		if e.IsDir() && checkID(e.Name()) == nil {
			ids = append(ids, e.Name())
		}
	}
	return ids, nil
}

// Verify checks that manifest.json has the hash manifestSHA and that the copy
// holds exactly the files it lists, each with the listed size and hash. The
// error names the first wrong file.
func Verify(dir, id, manifestSHA string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := verify(filepath.Join(dir, id), id, manifestSHA); err != nil {
		return fmt.Errorf("preserve: %w", err)
	}
	return nil
}

func readManifest(folder, id string) (Manifest, error) {
	var m Manifest
	if err := checkFolder(folder); err != nil {
		return m, err
	}
	path := filepath.Join(folder, manifestFile)
	if err := checkRegular(path); err != nil {
		return m, fmt.Errorf("%s: %w", manifestFile, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return m, err
	}
	// The decoder's error is dropped: it can quote the file.
	if json.Unmarshal(b, &m) != nil || m.Version != version {
		return Manifest{}, errors.New(manifestFile + ": not a manifest")
	}
	if m.ID != id {
		return Manifest{}, errors.New(manifestFile + ": of another copy")
	}
	sum := sha256.Sum256(b)
	m.SHA256 = hex.EncodeToString(sum[:])
	return m, nil
}

func verify(folder, id, manifestSHA string) error {
	m, err := readManifest(folder, id)
	if err != nil {
		return err
	}
	if m.SHA256 != manifestSHA {
		return errors.New(manifestFile + ": content changed")
	}
	// Every copy has these, whatever else it holds.
	for _, name := range []string{"dhcpd.conf", "model.json", "mooring.db", restoreFile} {
		if !slices.ContainsFunc(m.Files, func(f File) bool { return f.Name == name }) {
			return errors.New(manifestFile + ": not a manifest")
		}
	}
	listed := map[string]bool{manifestFile: true}
	for _, f := range m.Files {
		if f.Name != filepath.Base(f.Name) || f.Name == ".." || listed[f.Name] {
			return errors.New(manifestFile + ": not a manifest")
		}
		listed[f.Name] = true
		if err := checkFile(filepath.Join(folder, f.Name), f); err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !listed[e.Name()] {
			return fmt.Errorf("%s: not part of the copy", e.Name())
		}
	}
	return nil
}

func checkFile(path string, want File) error {
	if err := checkRegular(path); err != nil {
		return err
	}
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()
	got, err := hashTo(io.Discard, src)
	switch {
	case err != nil:
		return err
	case got.Size != want.Size:
		return errors.New("size changed")
	case got.SHA256 != want.SHA256:
		return errors.New("content changed")
	}
	return nil
}

func checkRegular(path string) error {
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		// Not wrapped: fs.ErrNotExist means the copy itself is missing.
		return errors.New("missing")
	case err != nil:
		return err
	case !fi.Mode().IsRegular():
		return errors.New("not a regular file")
	}
	return nil
}

// checkFolder refuses anything but a real folder, a symlink included.
func checkFolder(path string) error {
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s: not a folder", filepath.Base(path))
	}
	return nil
}

// Remove deletes the copy dir/<id>; a missing one is not an error. It is
// renamed out of the way first, so it is never seen half removed.
func Remove(dir, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	if err := remove(dir, id); err != nil {
		return fmt.Errorf("preserve: %w", err)
	}
	return nil
}

func remove(dir, id string) error {
	folder := filepath.Join(dir, id)
	work := filepath.Join(dir, tmpPrefix+id)
	if err := checkFolder(folder); errors.Is(err, fs.ErrNotExist) {
		// A removal that failed after the rename left work behind.
		return os.RemoveAll(work)
	} else if err != nil {
		return err
	}
	if err := os.RemoveAll(work); err != nil {
		return err
	}
	if err := os.Rename(folder, work); err != nil {
		return err
	}
	if err := os.RemoveAll(work); err != nil {
		return err
	}
	return syncDir(dir)
}

// Clean removes what an interrupted Create or Remove left in dir. It must
// not run while either does.
func Clean(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("preserve: %w", err)
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), tmpPrefix) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return fmt.Errorf("preserve: %w", err)
		}
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("preserve: %w", err)
	}
	return nil
}

// checkID accepts only a canonical UUID, so an id never names another path.
func checkID(id string) error {
	if u, err := uuid.Parse(id); err != nil || u.String() != id {
		return errors.New("preserve: not a copy id")
	}
	return nil
}

// makeDir creates dir (mode 0700) when missing and makes its entry durable.
func makeDir(dir string) error {
	if _, err := os.Stat(dir); err == nil || !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	return syncDir(filepath.Dir(dir))
}

// writeNew creates path (mode 0600, never an existing one) from r, hashing
// while writing, and fsyncs it.
func writeNew(path string, r io.Reader) (_ File, err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return File{}, err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return File{}, err
	}
	out, err := hashTo(f, r)
	if err != nil {
		return File{}, err
	}
	return out, f.Sync()
}

// seal sets the mode of a file written by someone else, hashes it by reading
// it back and fsyncs it.
func seal(path string) (File, error) {
	if err := checkRegular(path); err != nil {
		return File{}, err
	}
	f, err := os.Open(path)
	if err != nil {
		return File{}, err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		return File{}, err
	}
	out, err := hashTo(io.Discard, f)
	if err != nil {
		return File{}, err
	}
	return out, f.Sync()
}

// hashTo copies r to w and returns the size and hash of what it copied.
func hashTo(w io.Writer, r io.Reader) (File, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), r)
	if err != nil {
		return File{}, err
	}
	return File{Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

// syncDir fsyncs a folder so a create or rename in it is durable.
func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
