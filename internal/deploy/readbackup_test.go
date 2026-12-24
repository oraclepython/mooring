package deploy

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

func TestReadBackup(t *testing.T) {
	const name = "dhcpd.conf.mooring-20261224T100000Z-12345678"
	dep := store.Deployment{ID: "aaaa-12345678", Backup: name}
	setup := func(t *testing.T) (*Deployer, string, string) {
		t.Helper()
		d := &Deployer{ConfigDir: t.TempDir(), LiveName: "dhcpd.conf", DataDir: t.TempDir()}
		data := filepath.Join(d.DataDir, "backups")
		if err := os.Mkdir(data, 0o700); err != nil {
			t.Fatal(err)
		}
		return d, filepath.Join(d.ConfigDir, name), filepath.Join(data, name)
	}
	write := func(t *testing.T, path, s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// refused fails unless err is not ErrNoBackup, says want and names no
	// path or file.
	refused := func(t *testing.T, d *Deployer, b []byte, err error, want string) {
		t.Helper()
		if err == nil || b != nil || errors.Is(err, ErrNoBackup) {
			t.Fatalf("got %q, %v", b, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, want) {
			t.Errorf("error %q does not say %q", msg, want)
		}
		for _, s := range []string{d.ConfigDir, d.DataDir, "mooring-2026", ".."} {
			if strings.Contains(msg, s) {
				t.Errorf("error %q holds %q", msg, s)
			}
		}
	}

	t.Run("config folder first", func(t *testing.T) {
		d, c, data := setup(t)
		write(t, c, "config\n")
		write(t, data, "data\n")
		if b, err := d.ReadBackup(dep); err != nil || string(b) != "config\n" {
			t.Fatalf("got %q, %v", b, err)
		}
	})
	t.Run("data folder only", func(t *testing.T) {
		d, _, data := setup(t)
		write(t, data, "data\n")
		if b, err := d.ReadBackup(dep); err != nil || string(b) != "data\n" {
			t.Fatalf("got %q, %v", b, err)
		}
	})
	t.Run("neither", func(t *testing.T) {
		d, _, _ := setup(t)
		if _, err := d.ReadBackup(dep); !errors.Is(err, ErrNoBackup) {
			t.Fatal(err)
		}
	})
	t.Run("empty name", func(t *testing.T) {
		d, _, _ := setup(t)
		if _, err := d.ReadBackup(store.Deployment{ID: dep.ID}); !errors.Is(err, ErrNoBackup) {
			t.Fatal(err)
		}
	})
	t.Run("foreign name", func(t *testing.T) {
		for _, n := range []string{"../x", "dhcpd.conf.mooring-20261224T100000Z-87654321", "dhcpd.conf"} {
			d, _, _ := setup(t)
			write(t, filepath.Join(d.ConfigDir, n), "foreign\n")
			b, err := d.ReadBackup(store.Deployment{ID: dep.ID, Backup: n})
			refused(t, d, b, err, "not one of Mooring's")
		}
	})
	t.Run("symlink", func(t *testing.T) {
		d, c, data := setup(t)
		target := filepath.Join(t.TempDir(), "target")
		write(t, target, "target\n")
		write(t, data, "data\n")
		if err := os.Symlink(target, c); err != nil {
			t.Fatal(err)
		}
		b, err := d.ReadBackup(dep)
		refused(t, d, b, err, "config folder: not a regular file")
	})
	t.Run("directory", func(t *testing.T) {
		d, _, data := setup(t)
		if err := os.Mkdir(data, 0o700); err != nil {
			t.Fatal(err)
		}
		b, err := d.ReadBackup(dep)
		refused(t, d, b, err, "data folder: not a regular file")
	})
	t.Run("too large", func(t *testing.T) {
		d, c, _ := setup(t)
		write(t, c, strings.Repeat("x", int(live.DefaultMax)))
		if b, err := d.ReadBackup(dep); err != nil || int64(len(b)) != live.DefaultMax {
			t.Fatalf("at the limit: %d, %v", len(b), err)
		}
		write(t, c, strings.Repeat("x", int(live.DefaultMax)+1))
		b, err := d.ReadBackup(dep)
		refused(t, d, b, err, "too large")
	})
}
