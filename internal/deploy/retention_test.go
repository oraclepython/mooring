package deploy

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

var retNow = time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

func retRow(id string, status store.DeploymentStatus, age time.Duration) store.Deployment {
	return store.Deployment{ID: id, Status: status, Started: retNow.Add(-age)}
}

// retRows is n rows "<prefix>00".. with the given status, the first the
// oldest, each a minute newer than the one before; the oldest has age.
func retRows(prefix string, n int, status store.DeploymentStatus, age time.Duration) []store.Deployment {
	var out []store.Deployment
	for i := range n {
		out = append(out, retRow(fmt.Sprintf("%s%02d", prefix, i), status, age-time.Duration(i)*time.Minute))
	}
	return out
}

func retIDs(list []store.Deployment) []string {
	var out []string
	for _, d := range list {
		out = append(out, d.ID)
	}
	return out
}

func TestExpired(t *testing.T) {
	const applied, failed = store.DeploymentApplied, store.DeploymentFailed
	std := Policy{30, 10, 6, false}
	sixMonths := retNow.Sub(time.Date(2026, 6, 30, 12, 0, 0, 0, time.UTC))
	old := 31 * day
	newer := retRows("n", 12, applied, day)
	same := func() []store.Deployment {
		var out []store.Deployment
		for i := range 12 {
			out = append(out, retRow(fmt.Sprintf("s%02d", 11-i), applied, old))
		}
		return out
	}()
	for _, tc := range []struct {
		name string
		list []store.Deployment
		p    Policy
		want []string
	}{
		{"exactly 30 days stays", append(slices.Clone(newer), retRow("x", applied, 30*day)), std, nil},
		{"a second over 30 days goes", append(slices.Clone(newer), retRow("x", applied, 30*day+time.Second)), std, []string{"x"}},
		{"11 applied all stay", retRows("a", 11, applied, old), std, nil},
		{"12th applied goes", retRows("a", 12, applied, old), std, []string{"a00"}},
		{"same start, lowest id goes", same, std, []string{"s00"}},
		{"failed do not count", append(retRows("f", 5, failed, old-time.Hour), retRows("a", 11, applied, old)...), std,
			[]string{"f00", "f01", "f02", "f03", "f04"}},
		{"newer failed take no place", append(retRows("a", 11, applied, old), retRows("f", 5, failed, day)...), std, nil},
		{"past six months all go", retRows("a", 11, applied, sixMonths+11*time.Minute), Policy{30, 20, 6, false},
			retIDs(retRows("a", 11, applied, 0))},
		{"a second past six months", []store.Deployment{retRow("x", applied, sixMonths+time.Second)}, std, []string{"x"}},
		{"exactly six months stays", []store.Deployment{retRow("x", applied, sixMonths)}, std, nil},
		{"running never goes", []store.Deployment{retRow("x", store.DeploymentRunning, 215*day)}, std, nil},
		{"days off", []store.Deployment{retRow("young", failed, 100*day), retRow("old", failed, 200*day)}, Policy{0, 10, 6, false}, []string{"old"}},
		{"months off", append(retRows("a", 11, applied, 400*day), retRow("f", failed, old)), Policy{30, 10, 0, false}, []string{"f"}},
		{"both off", []store.Deployment{retRow("x", failed, 400*day)}, Policy{0, 10, 0, false}, nil},
		{"keep 0 keeps the newest applied", retRows("a", 2, applied, old), Policy{30, 0, 6, false}, []string{"a00"}},
		{"empty", nil, std, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retIDs(Expired(tc.list, tc.p, retNow)); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestExpiredAutomatic: a clean-up nobody asked for spares the newest Keep+1
// applied deployments from the hard limit too (B-200).
func TestExpiredAutomatic(t *testing.T) {
	const applied, failed = store.DeploymentApplied, store.DeploymentFailed
	ancient := 3000 * day // as after a start with the clock years ahead
	for _, tc := range []struct {
		name string
		list []store.Deployment
		p    Policy
		want []string
	}{
		{"the newest 11 stay", retRows("a", 13, applied, ancient), Policy{30, 10, 6, true}, []string{"a00", "a01"}},
		{"the number is the setting", retRows("a", 5, applied, ancient), Policy{30, 2, 6, true}, []string{"a00", "a01"}},
		{"keep 0 spares the current one", retRows("a", 2, applied, ancient), Policy{30, 0, 6, true}, []string{"a00"}},
		{"without the normal rule", retRows("a", 12, applied, ancient), Policy{0, 10, 6, true}, []string{"a00"}},
		{"failed ones are not spared", append(retRows("a", 11, applied, ancient), retRow("f", failed, ancient)),
			Policy{30, 10, 6, true}, []string{"f"}},
		{"on demand all go", retRows("a", 2, applied, ancient), Policy{30, 10, 6, false}, []string{"a00", "a01"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := retIDs(Expired(tc.list, tc.p, retNow)); !slices.Equal(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestExpiredOrder(t *testing.T) {
	list := []store.Deployment{
		retRow("c", store.DeploymentFailed, 40*day), retRow("d", store.DeploymentFailed, 35*day),
		retRow("b", store.DeploymentFailed, 50*day), retRow("a", store.DeploymentFailed, 40*day),
	}
	in := retIDs(list)
	want := []string{"b", "a", "c", "d"}
	for range 2 {
		if got := retIDs(Expired(list, Policy{30, 10, 6, false}, retNow)); !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		if !slices.Equal(retIDs(list), in) {
			t.Errorf("input reordered: %v", retIDs(list))
		}
		slices.Reverse(list)
		slices.Reverse(in)
	}
}

func TestExpiredClockBehind(t *testing.T) {
	old := retRow("old", store.DeploymentFailed, 400*day)
	future := retRow("future", store.DeploymentApplied, -time.Second)
	list := []store.Deployment{old, future}
	if got := Expired(list, Policy{30, 10, 6, false}, retNow); got != nil {
		t.Errorf("Expired = %v, want none", retIDs(got))
	}
	if !ClockBehind(list, retNow) {
		t.Error("ClockBehind = false for a row in the future")
	}
	if ClockBehind([]store.Deployment{old, retRow("now", store.DeploymentApplied, 0)}, retNow) {
		t.Error("ClockBehind = true for a row started now")
	}
}

func TestMonthsBefore(t *testing.T) {
	date := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 12, 30, 0, 0, time.UTC) }
	for _, tc := range []struct{ in, want time.Time }{
		{date(2026, 8, 31), date(2026, 2, 28)},
		{date(2028, 8, 31), date(2028, 2, 29)},
		{date(2026, 12, 31), date(2026, 6, 30)},
		{date(2026, 12, 30), date(2026, 6, 30)},
	} {
		if got := monthsBefore(tc.in, 6); !got.Equal(tc.want) {
			t.Errorf("monthsBefore(%v, 6) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

const retID = "01890000-0000-7000-8000-0000abcd1234"

const retBackup = "dhcpd.conf.mooring-20261101T101112Z-abcd1234"

// retSetup is a Deployer with a data/backups folder, and the two places of
// the backup name.
func retSetup(t *testing.T, name string) (d *Deployer, inConfig, inData string) {
	t.Helper()
	d, _, _ = setup(t)
	backups := filepath.Join(d.DataDir, "backups")
	if err := os.MkdirAll(backups, 0o700); err != nil {
		t.Fatal(err)
	}
	return d, filepath.Join(d.ConfigDir, name), filepath.Join(backups, name)
}

func retWrite(t *testing.T, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func retExists(t *testing.T, want bool, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if _, err := os.Lstat(p); (err == nil) != want {
			t.Errorf("%s exists = %v, want %v", p, err == nil, want)
		}
	}
}

func TestRemoveBackups(t *testing.T) {
	for _, tc := range []struct {
		name             string
		inConfig, inData bool
	}{{"both", true, true}, {"config only", true, false}, {"data only", false, true}, {"neither", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			d, c, dd := retSetup(t, retBackup)
			if tc.inConfig {
				retWrite(t, c)
			}
			if tc.inData {
				retWrite(t, dd)
			}
			other := "dhcpd.conf.mooring-20261101T101112Z-99999999"
			neighbours := []string{d.LivePath(), filepath.Join(d.ConfigDir, other), filepath.Join(d.DataDir, "backups", other),
				c + ".bak", dd + ".bak", filepath.Join(d.DataDir, "preserved", retBackup)}
			retWrite(t, neighbours[1:]...)
			if err := d.RemoveBackups(store.Deployment{ID: retID, Backup: retBackup}); err != nil {
				t.Fatal(err)
			}
			retExists(t, false, c, dd)
			retExists(t, true, neighbours...)
		})
	}
}

// A row without a backup name whose deployment left no file: nothing goes,
// also when the folders are not there.
func TestRemoveBackupsNone(t *testing.T) {
	d, _, _ := setup(t)
	calls := 0
	old := osRemove
	t.Cleanup(func() { osRemove = old })
	osRemove = func(p string) error { calls++; return old(p) }
	if err := d.RemoveBackups(store.Deployment{ID: retID}); err != nil || calls != 0 {
		t.Errorf("err %v, %d removals, want neither", err, calls)
	}
	d.ConfigDir = filepath.Join(d.ConfigDir, "gone")
	if err := d.RemoveBackups(store.Deployment{ID: retID}); err != nil || calls != 0 {
		t.Errorf("no folders: err %v, %d removals, want neither", err, calls)
	}
}

// An interrupted deployment left its copies but not their name in the row.
func TestRemoveBackupsUnrecorded(t *testing.T) {
	for _, tc := range []struct {
		name             string
		inConfig, inData bool
	}{{"both", true, true}, {"config only", true, false}, {"data only", false, true}, {"record only", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			d, c, dd := retSetup(t, retBackup)
			if tc.inConfig {
				retWrite(t, c)
			}
			if tc.inData {
				retWrite(t, dd)
			}
			other := "dhcpd.conf.mooring-20261101T101112Z-99999999"
			foreign := "other.conf.mooring-20261101T101112Z-abcd1234"
			neighbours := []string{d.LivePath()}
			for _, dir := range []string{d.ConfigDir, filepath.Join(d.DataDir, "backups")} {
				for _, n := range []string{other, foreign, retBackup + ".bak", "x" + retBackup} {
					neighbours = append(neighbours, filepath.Join(dir, n))
				}
			}
			retWrite(t, neighbours[1:]...)
			if err := d.RemoveBackups(store.Deployment{ID: retID}); err != nil {
				t.Fatal(err)
			}
			retExists(t, false, c, dd)
			retExists(t, true, neighbours...)
		})
	}
}

func TestRemoveBackupsUnrecordedShortID(t *testing.T) {
	d, c, dd := retSetup(t, "dhcpd.conf.mooring-20261101T101112Z-abc")
	retWrite(t, c, dd)
	if err := d.RemoveBackups(store.Deployment{ID: "abc"}); err != nil {
		t.Fatal(err)
	}
	retExists(t, true, c, dd)
}

func TestRemoveBackupsUnrecordedNotRegular(t *testing.T) {
	d, c, dd := retSetup(t, retBackup)
	target := filepath.Join(t.TempDir(), "target")
	retWrite(t, c, target)
	if err := os.Symlink(target, dd); err != nil {
		t.Fatal(err)
	}
	err := d.RemoveBackups(store.Deployment{ID: retID})
	if err == nil || !strings.Contains(err.Error(), "data folder") || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
	retExists(t, true, c, dd, target)
}

func TestRemoveBackupsUnrecordedReadFailure(t *testing.T) {
	d, _, _ := setup(t)
	c := filepath.Join(d.ConfigDir, retBackup)
	retWrite(t, filepath.Join(d.DataDir, "backups")) // a file where the folder belongs
	for _, inConfig := range []bool{false, true} {
		if inConfig {
			retWrite(t, c)
		}
		err := d.RemoveBackups(store.Deployment{ID: retID})
		if err == nil || !strings.Contains(err.Error(), "remove backup: data folder:") {
			t.Errorf("config copy %v: err = %v", inConfig, err)
		}
	}
	retExists(t, true, c)
}

func TestRemoveBackupsName(t *testing.T) {
	for _, name := range []string{
		"dhcpd.conf.mooring-20261101T101112Z-deadbeef",
		"other.conf.mooring-20261101T101112Z-abcd1234",
		"xdhcpd.conf.mooring-20261101T101112Z-abcd1234",
		"dhcpdXconf.mooring-20261101T101112Z-abcd1234",
		"sub/" + retBackup,
		"../" + retBackup,
		"..",
		retBackup + ".bak",
		"dhcpd.conf.mooring-2026110T101112Z-abcd1234",
		"dhcpd.conf.mooring-20261101T10111Z-abcd1234",
		"dhcpd.conf",
	} {
		t.Run(name, func(t *testing.T) {
			d, c, dd := retSetup(t, name)
			var made []string
			if name != ".." {
				made = []string{c, dd}
				if name != "dhcpd.conf" {
					retWrite(t, made...)
				} else {
					retWrite(t, dd)
				}
			}
			err := d.RemoveBackups(store.Deployment{ID: retID, Backup: name})
			if err == nil || !strings.Contains(err.Error(), "backup name is not one of Mooring's") {
				t.Errorf("err = %v", err)
			}
			retExists(t, true, made...)
		})
	}
}

func TestRemoveBackupsLiveName(t *testing.T) {
	d, _, _ := setup(t)
	d.LiveName = "a.mooring-20261101T101112Z-abcd1234"
	retWrite(t, d.LivePath())
	if err := d.RemoveBackups(store.Deployment{ID: retID, Backup: d.LiveName}); err == nil {
		t.Error("the live file's name was accepted")
	}
	retExists(t, true, d.LivePath())
	b := d.LiveName + ".mooring-20261101T101112Z-abcd1234"
	retWrite(t, filepath.Join(d.ConfigDir, b))
	if err := d.RemoveBackups(store.Deployment{ID: retID, Backup: b}); err != nil {
		t.Fatal(err)
	}
	retExists(t, false, filepath.Join(d.ConfigDir, b))
	retExists(t, true, d.LivePath())
}

func TestRemoveBackupsNotRegular(t *testing.T) {
	for _, folder := range []string{"config folder", "data folder"} {
		for _, kind := range []string{"symlink", "directory"} {
			t.Run(folder+" "+kind, func(t *testing.T) {
				d, bad, other := retSetup(t, retBackup)
				if folder == "data folder" {
					bad, other = other, bad
				}
				retWrite(t, other)
				target := filepath.Join(t.TempDir(), "target")
				retWrite(t, target)
				var err error
				if kind == "symlink" {
					err = os.Symlink(target, bad)
				} else {
					err = os.Mkdir(bad, 0o700)
				}
				if err != nil {
					t.Fatal(err)
				}
				err = d.RemoveBackups(store.Deployment{ID: retID, Backup: retBackup})
				if err == nil || !strings.Contains(err.Error(), folder) || !strings.Contains(err.Error(), "not a regular file") {
					t.Errorf("err = %v", err)
				}
				retExists(t, true, bad, other, target)
			})
		}
	}
}

func TestRemoveBackupsLstatFailure(t *testing.T) {
	d, _, _ := setup(t)
	c := filepath.Join(d.ConfigDir, retBackup)
	retWrite(t, c, filepath.Join(d.DataDir, "backups")) // a file where the folder belongs
	err := d.RemoveBackups(store.Deployment{ID: retID, Backup: retBackup})
	if err == nil || !strings.Contains(err.Error(), "data folder") {
		t.Errorf("err = %v", err)
	}
	retExists(t, true, c)
}

func TestRemoveBackupsRemoveFailure(t *testing.T) {
	d, c, dd := retSetup(t, retBackup)
	retWrite(t, c, dd)
	hookFail(t, "remove:"+dd, 1)
	err := d.RemoveBackups(store.Deployment{ID: retID, Backup: retBackup})
	if err == nil || !strings.Contains(err.Error(), "data folder") || !strings.Contains(err.Error(), "injected remove failure") {
		t.Errorf("err = %v", err)
	}
	retExists(t, false, c)
	retExists(t, true, dd)
}
