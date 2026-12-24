package deploy

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

// Policy is the retention rule. A deployment older than Days goes unless it is one of the newest Keep+1 applied ones (the current one and the
// Keep before it); one older than MaxMonths goes whatever it is. 0 switches a rule off (Days, MaxMonths).
type Policy struct{ Days, Keep, MaxMonths int }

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
		tooOld := p.MaxMonths > 0 && d.Started.Before(monthsBefore(now, p.MaxMonths))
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

// RemoveBackups removes dep's backup from ConfigDir and DataDir/backups; a
// missing file is fine. It removes nothing when the name is not the one
// backup gives dep, or when either copy is not a regular file.
func (d *Deployer) RemoveBackups(dep store.Deployment) error {
	if dep.Backup == "" {
		return nil
	}
	name := regexp.MustCompile("^" + regexp.QuoteMeta(d.LiveName) + `\.mooring-[0-9]{8}T[0-9]{6}Z-` + regexp.QuoteMeta(idTail(dep.ID)) + "$")
	if !name.MatchString(dep.Backup) {
		return errors.New("remove backup: backup name is not one of Mooring's")
	}
	type copyIn struct{ role, dir string }
	var found []copyIn
	for _, c := range []copyIn{{"config folder", d.ConfigDir}, {"data folder", filepath.Join(d.DataDir, "backups")}} {
		fi, err := os.Lstat(filepath.Join(c.dir, dep.Backup))
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return fmt.Errorf("remove backup: %s: %w", c.role, err)
		case !fi.Mode().IsRegular():
			return fmt.Errorf("remove backup: %s: not a regular file", c.role)
		default:
			found = append(found, c)
		}
	}
	var errs []error
	for _, c := range found {
		if err := osRemove(filepath.Join(c.dir, dep.Backup)); err != nil {
			errs = append(errs, fmt.Errorf("remove backup: %s: %w", c.role, err))
			continue
		}
		if err := syncDir(c.dir); err != nil {
			errs = append(errs, fmt.Errorf("remove backup: %s: %w", c.role, err))
		}
	}
	return errors.Join(errs...)
}
