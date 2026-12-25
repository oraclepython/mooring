package deploy

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// Policy is the retention rule. A deployment older than Days goes unless it is one of the newest Keep+1 applied ones (the current one and the
// Keep before it); one older than MaxMonths goes whatever it is. 0 switches a rule off (Days, MaxMonths).
// Automatic is a clean-up nobody asked for: MaxMonths then spares those newest
// Keep+1 too, so that a clock far ahead cannot remove every deployment.
type Policy struct {
	Days, Keep, MaxMonths int
	Automatic             bool
}

// Expired returns the deployments of list that go under p, oldest first (by
// Started, then ID). A running one never goes, and nothing goes while the
// clock is behind (ClockBehind). list is not changed.
func Expired(list []store.Deployment, p Policy, now time.Time) []store.Deployment {
	if ClockBehind(list, now) {
		return nil
	}
	now = now.UTC()
	newestFirst := slices.SortedFunc(slices.Values(list), func(a, b store.Deployment) int {
		return cmp.Or(b.Started.Compare(a.Started), cmp.Compare(b.ID, a.ID))
	})
	var out []store.Deployment
	applied := 0
	for _, d := range newestFirst {
		keep := false
		if d.Status == store.DeploymentApplied {
			applied++
			keep = applied <= p.Keep+1
		}
		old := p.Days > 0 && !keep && d.Started.Before(now.AddDate(0, 0, -p.Days))
		tooOld := p.MaxMonths > 0 && !(keep && p.Automatic) && d.Started.Before(monthsBefore(now, p.MaxMonths))
		if d.Status != store.DeploymentRunning && (old || tooOld) {
			out = append(out, d)
		}
	}
	slices.Reverse(out)
	return out
}

// ClockBehind reports whether a deployment started after now: the clock went
// back, so ages cannot be trusted.
func ClockBehind(list []store.Deployment, now time.Time) bool {
	return slices.ContainsFunc(list, func(d store.Deployment) bool { return d.Started.After(now) })
}

// monthsBefore is t less n calendar months. Where that month has no such day
// it is the month's last day, never a day of the month after.
func monthsBefore(t time.Time, n int) time.Time {
	c := t.AddDate(0, -n, 0)
	if c.Day() != t.Day() {
		c = c.AddDate(0, 0, -c.Day())
	}
	return c
}

// backupPattern matches the name backup gives a backup of the deployment id.
func (d *Deployer) backupPattern(id string) *regexp.Regexp {
	return regexp.MustCompile("^" + regexp.QuoteMeta(d.LiveName) + `\.mooring-[0-9]{8}T[0-9]{6}Z-` + regexp.QuoteMeta(idTail(id)) + "$")
}

type backupFolder struct{ role, dir string }

// backupFolders are where a backup is kept, the config folder first.
func (d *Deployer) backupFolders() []backupFolder {
	return []backupFolder{{"config folder", d.ConfigDir}, {"data folder", filepath.Join(d.DataDir, "backups")}}
}

// ErrNoBackup is a deployment with no backup to read.
var ErrNoBackup = errors.New("no backup")

// ReadBackup returns dep's backup, the file as it was before dep: from
// ConfigDir, else from DataDir/backups. It is ErrNoBackup when dep names none
// or neither folder holds it. It reads nothing whose name is not the one
// backup gives dep, that is not a regular file (a link is never followed) or
// that is above live.DefaultMax bytes. No error holds a path or a file name.
// The bytes hold the file's secrets.
func (d *Deployer) ReadBackup(dep store.Deployment) ([]byte, error) {
	if err := d.checkBackupName(dep); err != nil {
		return nil, err
	}
	for b, err := range d.backupCopies(dep.Backup) {
		return b, err
	}
	return nil, ErrNoBackup
}

// checkBackupName is ErrNoBackup when dep names no backup, and an error when
// the name is not the one backup gives dep.
func (d *Deployer) checkBackupName(dep store.Deployment) error {
	if dep.Backup == "" {
		return ErrNoBackup
	}
	if !d.backupPattern(dep.ID).MatchString(dep.Backup) {
		return errors.New("read backup: backup name is not one of Mooring's")
	}
	return nil
}

// backupCopies yields each copy there is of the backup name, the config
// folder's first: its content, or why it cannot be read.
func (d *Deployer) backupCopies(name string) iter.Seq2[[]byte, error] {
	return func(yield func([]byte, error) bool) {
		for _, c := range d.backupFolders() {
			path := filepath.Join(c.dir, name)
			fi, err := os.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			var b []byte
			if err == nil {
				b, err = readRegular(path, fi)
			}
			if err != nil {
				if pe, ok := errors.AsType[*fs.PathError](err); ok {
					err = pe.Err // the path stays out
				}
				b, err = nil, fmt.Errorf("read backup: %s: %w", c.role, err)
			}
			if !yield(b, err) {
				return
			}
		}
	}
}

var errNotRegular = errors.New("not a regular file")

// readRegular reads the regular file at path, which Lstat answered fi for.
func readRegular(path string, fi fs.FileInfo) ([]byte, error) {
	if !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	// O_NOFOLLOW and O_NONBLOCK: the file may have been swapped for a link or
	// a pipe since Lstat.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err = f.Stat(); err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errNotRegular
	}
	b, err := io.ReadAll(io.LimitReader(f, live.DefaultMax+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > live.DefaultMax {
		return nil, errors.New("too large")
	}
	return b, nil
}

// RemoveBackups removes dep's backup from ConfigDir and DataDir/backups; a
// missing file is fine. It removes nothing when the name is not the one
// backup gives dep, or when a copy is not a regular file. A deployment that
// was interrupted has no name in its row: every file named as backup would
// name dep's goes.
func (d *Deployer) RemoveBackups(dep store.Deployment) error {
	if dep.Backup == "" && len(dep.ID) < 8 {
		return nil
	}
	name := d.backupPattern(dep.ID)
	if dep.Backup != "" && !name.MatchString(dep.Backup) {
		return errors.New("remove backup: backup name is not one of Mooring's")
	}
	folders := d.backupFolders()
	var names []string
	if dep.Backup != "" {
		names = []string{dep.Backup}
	} else {
		for _, c := range folders {
			entries, err := os.ReadDir(c.dir)
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("remove backup: %s: %w", c.role, err)
			}
			for _, e := range entries {
				if name.MatchString(e.Name()) {
					names = append(names, e.Name())
				}
			}
		}
		slices.Sort(names)
		names = slices.Compact(names)
	}
	type file struct{ role, dir, path string }
	var found []file
	for _, c := range folders {
		for _, n := range names {
			path := filepath.Join(c.dir, n)
			fi, err := os.Lstat(path)
			switch {
			case errors.Is(err, fs.ErrNotExist):
			case err != nil:
				return fmt.Errorf("remove backup: %s: %w", c.role, err)
			case !fi.Mode().IsRegular():
				return fmt.Errorf("remove backup: %s: not a regular file", c.role)
			default:
				found = append(found, file{c.role, c.dir, path})
			}
		}
	}
	var errs []error
	for _, f := range found {
		if err := osRemove(f.path); err != nil {
			errs = append(errs, fmt.Errorf("remove backup: %s: %w", f.role, err))
			continue
		}
		if err := syncDir(f.dir); err != nil {
			errs = append(errs, fmt.Errorf("remove backup: %s: %w", f.role, err))
		}
	}
	return errors.Join(errs...)
}
