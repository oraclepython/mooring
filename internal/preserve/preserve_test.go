package preserve

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	id1    = "3b1f8a52-6c0e-4d7a-9a57-1d2f4e6b8c90"
	id2    = "9e4c2d17-0b8a-4f33-8c61-7a5d2b9e1f04"
	marker = "TOPSECRETMARKER"
	leases = "lease 10.0.0.5 {}\n"
)

func input(t *testing.T, id string) Input {
	t.Helper()
	lp := filepath.Join(t.TempDir(), "dhcpd.leases")
	if err := os.WriteFile(lp, []byte(leases), 0o644); err != nil {
		t.Fatal(err)
	}
	return Input{
		ID:         id,
		Created:    time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		Note:       "before the move",
		RevisionID: "rev-1",
		Deployment: []byte(`{"id":"d1"}`),
		Conf:       []byte("key k { secret " + marker + "; };\r\n\x00"),
		LeasesPath: lp,
		Model:      []byte(`{"hosts":[]}`),
		Snapshot: func(_ context.Context, path string) error {
			return os.WriteFile(path, []byte("database"), 0o600)
		},
	}
}

func create(t *testing.T, dir, id string) Manifest {
	t.Helper()
	m, err := Create(context.Background(), dir, input(t, id))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// names lists a folder's entries; a missing folder has none.
func names(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func wantMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != mode {
		t.Errorf("%s: mode %v, want %v", path, fi.Mode().Perm(), mode)
	}
}

// wantErr also checks that no error carries file content.
func wantErr(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want one containing %q", err, want)
		return
	}
	if !strings.HasPrefix(err.Error(), "preserve: ") {
		t.Errorf("err = %v, want the preserve: prefix", err)
	}
	if strings.Contains(err.Error(), marker) {
		t.Errorf("error leaks content: %v", err)
	}
}

func TestCreate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "preserved")
	in := input(t, id1)
	m, err := Create(context.Background(), dir, in)
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(dir, id1)
	want := map[string]string{
		"RESTORE.txt":     restoreText,
		"deployment.json": string(in.Deployment),
		"dhcpd.conf":      string(in.Conf),
		"dhcpd.leases":    leases,
		"model.json":      string(in.Model),
		"mooring.db":      "database",
	}
	wantNames := []string{"RESTORE.txt", "deployment.json", "dhcpd.conf", "dhcpd.leases", "model.json", "mooring.db"}
	if got := names(t, dir); !slices.Equal(got, []string{id1}) {
		t.Errorf("dir holds %v", got)
	}
	if got := names(t, folder); !slices.Equal(got, []string{"RESTORE.txt", "deployment.json", "dhcpd.conf", "dhcpd.leases", "manifest.json", "model.json", "mooring.db"}) {
		t.Errorf("copy holds %v", got)
	}
	wantMode(t, dir, 0o700)
	wantMode(t, folder, 0o700)
	wantMode(t, filepath.Join(folder, "manifest.json"), 0o600)

	var got []string
	var size int64
	for _, f := range m.Files {
		got = append(got, f.Name)
		content := want[f.Name]
		if read(t, filepath.Join(folder, f.Name)) != content {
			t.Errorf("%s: wrong content", f.Name)
		}
		wantMode(t, filepath.Join(folder, f.Name), 0o600)
		sum := sha256.Sum256([]byte(content))
		if f.Size != int64(len(content)) || f.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("%s: size %d, hash %s", f.Name, f.Size, f.SHA256)
		}
		size += int64(len(content))
	}
	if !slices.Equal(got, wantNames) {
		t.Errorf("manifest files %v", got)
	}
	if m.Size() != size {
		t.Errorf("Size() = %d, want %d", m.Size(), size)
	}
	if m.Version != 1 || m.ID != id1 || !m.Created.Equal(in.Created) || m.Note != in.Note || m.RevisionID != "rev-1" || m.LeasesAbsent {
		t.Errorf("manifest = %+v", m)
	}
	var onDisk Manifest
	if err := json.Unmarshal([]byte(read(t, filepath.Join(folder, "manifest.json"))), &onDisk); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(onDisk, m) {
		t.Errorf("manifest.json = %+v, returned %+v", onDisk, m)
	}
}

func TestCreateLeftOut(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Input)
		file   string
		absent bool
	}{
		"no deployment": {func(in *Input) { in.Deployment = nil }, "deployment.json", false},
		"no leases":     {func(in *Input) { in.LeasesPath += ".none" }, "dhcpd.leases", true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			in := input(t, id1)
			tc.change(&in)
			m, err := Create(context.Background(), dir, in)
			if err != nil {
				t.Fatal(err)
			}
			if slices.Contains(names(t, filepath.Join(dir, id1)), tc.file) {
				t.Errorf("%s was written", tc.file)
			}
			if m.LeasesAbsent != tc.absent || len(m.Files) != 5 {
				t.Errorf("manifest = %+v", m)
			}
			if err := Verify(dir, id1); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestCreateFailureLeavesNothing(t *testing.T) {
	boom := errors.New("boom")
	for name, tc := range map[string]struct {
		change func(*Input, context.CancelFunc)
		want   error
	}{
		"leases is a folder":      {func(in *Input, _ context.CancelFunc) { in.LeasesPath = filepath.Dir(in.LeasesPath) }, nil},
		"leases cannot be opened": {func(in *Input, _ context.CancelFunc) { in.LeasesPath += "/x" }, nil},
		"snapshot fails": {func(in *Input, _ context.CancelFunc) {
			in.Snapshot = func(context.Context, string) error { return boom }
		}, boom},
		"cancelled before": {func(in *Input, cancel context.CancelFunc) {
			in.Snapshot = func(context.Context, string) error {
				t.Error("a file was written after the cancel")
				return nil
			}
			cancel()
		}, context.Canceled},
		"cancelled between files": {func(in *Input, cancel context.CancelFunc) {
			snapshot := in.Snapshot
			in.Snapshot = func(ctx context.Context, path string) error {
				defer cancel()
				return snapshot(ctx, path)
			}
		}, context.Canceled},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			in := input(t, id1)
			tc.change(&in, cancel)
			_, err := Create(ctx, dir, in)
			wantErr(t, err, "")
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
			if got := names(t, dir); len(got) != 0 {
				t.Errorf("left behind: %v", got)
			}
		})
	}
}

func TestCreateExisting(t *testing.T) {
	for name, prepare := range map[string]func(*testing.T, string){
		"a copy":          func(t *testing.T, dir string) { create(t, dir, id1) },
		"an empty folder": func(t *testing.T, dir string) { os.Mkdir(filepath.Join(dir, id1), 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			prepare(t, dir)
			before := names(t, filepath.Join(dir, id1))
			in := input(t, id1)
			in.Conf = []byte("other " + marker)
			_, err := Create(context.Background(), dir, in)
			wantErr(t, err, "exists")
			if !errors.Is(err, fs.ErrExist) {
				t.Errorf("err = %v, want fs.ErrExist", err)
			}
			if got := names(t, dir); !slices.Equal(got, []string{id1}) {
				t.Errorf("dir holds %v", got)
			}
			if got := names(t, filepath.Join(dir, id1)); !slices.Equal(got, before) {
				t.Errorf("copy changed: %v", got)
			}
			if len(before) != 0 {
				if err := Verify(dir, id1); err != nil {
					t.Error(err)
				}
			}
		})
	}
}

func TestBadID(t *testing.T) {
	for _, id := range []string{"", ".", "..", "a/b", strings.ToUpper(id1), "{" + id1 + "}", "urn:uuid:" + id1} {
		root := t.TempDir()
		dir := filepath.Join(root, "preserved")
		in := input(t, id)
		_, err := Create(context.Background(), dir, in)
		wantErr(t, err, "not a copy id")
		wantErr(t, Verify(dir, id), "not a copy id")
		wantErr(t, Remove(dir, id), "not a copy id")
		if got := names(t, root); len(got) != 0 {
			t.Errorf("%q: created %v", id, got)
		}
	}
}

func TestVerify(t *testing.T) {
	change := func(t *testing.T, path string, f func([]byte) []byte) {
		t.Helper()
		if err := os.WriteFile(path, f([]byte(read(t, path))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		damage func(t *testing.T, folder string)
		want   string
	}{
		"clean": {func(*testing.T, string) {}, ""},
		"same length": {func(t *testing.T, f string) {
			change(t, filepath.Join(f, "dhcpd.conf"), func(b []byte) []byte { b[0] ^= 1; return b })
		}, "dhcpd.conf: content changed"},
		"truncated": {func(t *testing.T, f string) {
			change(t, filepath.Join(f, "dhcpd.leases"), func(b []byte) []byte { return b[:3] })
		}, "dhcpd.leases: size changed"},
		"missing": {func(t *testing.T, f string) { os.Remove(filepath.Join(f, "mooring.db")) }, "mooring.db: missing"},
		"extra":   {func(t *testing.T, f string) { os.WriteFile(filepath.Join(f, "x"), nil, 0o600) }, "x: not part of the copy"},
		"symlink": {func(t *testing.T, f string) {
			p := filepath.Join(f, "dhcpd.conf")
			other := filepath.Join(t.TempDir(), "same")
			os.WriteFile(other, []byte(read(t, p)), 0o600)
			os.Remove(p)
			os.Symlink(other, p)
		}, "dhcpd.conf: not a regular file"},
		"no manifest": {func(t *testing.T, f string) { os.Remove(filepath.Join(f, "manifest.json")) }, "manifest.json: missing"},
		"damaged manifest": {func(t *testing.T, f string) {
			os.WriteFile(filepath.Join(f, "manifest.json"), []byte(marker), 0o600)
		}, "manifest.json: not a manifest"},
		"unknown version": {func(t *testing.T, f string) {
			change(t, filepath.Join(f, "manifest.json"), func(b []byte) []byte {
				return []byte(strings.ReplaceAll(string(b), `"version": 1`, `"version": 2`))
			})
		}, "manifest.json: not a manifest"},
		"another id": {func(t *testing.T, f string) {
			change(t, filepath.Join(f, "manifest.json"), func(b []byte) []byte {
				return []byte(strings.ReplaceAll(string(b), id1, id2))
			})
		}, "manifest.json: of another copy"},
		"folder is a symlink": {func(t *testing.T, f string) {
			moved := f + "-moved"
			os.Rename(f, moved)
			os.Symlink(moved, f)
		}, "not a folder"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			create(t, dir, id1)
			tc.damage(t, filepath.Join(dir, id1))
			err := Verify(dir, id1)
			if tc.want == "" {
				if err != nil {
					t.Error(err)
				}
				return
			}
			wantErr(t, err, tc.want)
		})
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	create(t, dir, id1)
	create(t, dir, id2)
	if err := Remove(dir, id1); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{id2}) {
		t.Errorf("dir holds %v", got)
	}
	if err := Remove(dir, id1); err != nil {
		t.Errorf("missing copy: %v", err)
	}
	if err := Remove(filepath.Join(dir, "none"), id1); err != nil {
		t.Errorf("missing dir: %v", err)
	}

	target := t.TempDir()
	os.WriteFile(filepath.Join(target, "keep"), nil, 0o600)
	if err := os.Symlink(target, filepath.Join(dir, id1)); err != nil {
		t.Fatal(err)
	}
	wantErr(t, Remove(dir, id1), "not a folder")
	if got := names(t, target); !slices.Equal(got, []string{"keep"}) {
		t.Errorf("symlink target holds %v", got)
	}
	if got := names(t, dir); !slices.Equal(got, []string{id1, id2}) {
		t.Errorf("dir holds %v", got)
	}
}

func TestClean(t *testing.T) {
	dir := t.TempDir()
	create(t, dir, id1)
	os.Mkdir(filepath.Join(dir, ".tmp-"+id2), 0o700)
	os.WriteFile(filepath.Join(dir, ".tmp-"+id2, "dhcpd.conf"), nil, 0o600)
	os.WriteFile(filepath.Join(dir, "other"), nil, 0o600)
	if err := Clean(dir); err != nil {
		t.Fatal(err)
	}
	if got := names(t, dir); !slices.Equal(got, []string{id1, "other"}) {
		t.Errorf("dir holds %v", got)
	}
	if err := Clean(filepath.Join(dir, "none")); err != nil {
		t.Errorf("missing dir: %v", err)
	}
}
