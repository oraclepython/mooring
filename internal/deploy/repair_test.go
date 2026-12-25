package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

const testBackup = "dhcpd.conf.mooring-20261225T120000Z-56789abc"

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

var errUnreachable = &net.OpError{Op: "dial", Net: "unix", Err: errors.New("no socket")}

// watch records each WaitReady's since and runs during while it "waits".
type watch struct {
	*deploytest.Helper
	since  []time.Time
	during func(n int)
}

func (w *watch) WaitReady(ctx context.Context, since time.Time, timeout time.Duration) error {
	w.since = append(w.since, since)
	if w.during != nil {
		w.during(len(w.since))
	}
	return w.Helper.WaitReady(ctx, since, timeout)
}

// put writes content at path with mode and modification time at.
func put(t *testing.T, path, content string, mode os.FileMode, at time.Time) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), mode),
		os.Chmod(path, mode), os.Chtimes(path, at, at)); err != nil {
		t.Fatal(err)
	}
}

var written = time.Date(2026, 12, 24, 10, 0, 0, 123456789, time.UTC)

// stamp is what a write of the file would change.
func stamp(t *testing.T, path string) (uint64, time.Time) {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Sys().(*syscall.Stat_t).Ino, fi.ModTime()
}

// TestInstallMarks: each mark is stored before the rename it announces, and
// the backup it names is on disk by then.
func TestInstallMarks(t *testing.T) {
	d, h, _ := setup(t)
	h.WaitErrs = []error{errors.New("down")}
	got := stepLog(d)
	d.Mark = func(mark, backup string) error {
		if !backupName.MatchString(backup) {
			t.Errorf("backup %q", backup)
		} else if b := readFile(t, filepath.Join(d.ConfigDir, backup)); b != oldConf {
			t.Errorf("backup holds %q", b)
		}
		*got = append(*got, "mark:"+mark)
		return nil
	}
	old := osRename
	t.Cleanup(func() { osRename = old })
	osRename = func(a, b string) error {
		*got = append(*got, "rename")
		return old(a, b)
	}
	if res, err := install(d); err == nil || res.Status != store.DeploymentRestored {
		t.Fatalf("%+v %v", res, err)
	}
	want := "test:start test:ok backup:start backup:ok mark:install install:start rename install:ok " +
		"restart:start restart:ok wait-ready:start wait-ready:failed mark:restore restore:start rename restore:ok"
	if s := strings.Join(*got, " "); s != want {
		t.Fatalf("got  %q\nwant %q", s, want)
	}
}

func TestInstallMarkRefused(t *testing.T) {
	d, h, _ := setup(t)
	path := d.LivePath()
	put(t, path, oldConf, 0o640, written)
	ino, at := stamp(t, path)
	got := stepLog(d)
	d.Mark = func(string, string) error { return errors.New("disk full") }
	res, err := install(d)
	var de *Error
	if !errors.As(err, &de) || !errors.Is(err, ErrMark) || de.Step != StepInstall || res.Status != store.DeploymentFailed {
		t.Fatalf("%+v %v", res, err)
	}
	if i, a := stamp(t, path); i != ino || !a.Equal(at) || readFile(t, path) != oldConf {
		t.Fatal("the live file was written")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if slices.Contains(h.CallList(), "restart") {
		t.Fatal("restarted")
	}
	if readFile(t, filepath.Join(d.ConfigDir, res.Backup)) != oldConf {
		t.Fatal("the backup is gone")
	}
	if s := strings.Join(*got, " "); !strings.HasSuffix(s, "backup:ok install:start install:failed") {
		t.Fatalf("steps %q", s)
	}
}

func TestRestoreMarkFails(t *testing.T) {
	d, h, logs := setup(t)
	h.WaitErrs = []error{errors.New("down")}
	d.Mark = func(mark, _ string) error {
		if mark == MarkRestore {
			return errors.New("database is locked")
		}
		return nil
	}
	res, err := install(d)
	if err == nil || errors.Is(err, ErrMark) || res.Status != store.DeploymentRestored {
		t.Fatalf("%+v %v", res, err)
	}
	if readFile(t, d.LivePath()) != oldConf || len(h.LiveAtRestart) != 2 || string(h.LiveAtRestart[1]) != oldConf {
		t.Fatal("the old file was not put back and restarted on")
	}
	out := logs.String()
	if n := strings.Count(out, "the put-back could not be marked; the old file is put back all the same"); n != 1 ||
		!strings.Contains(out, "*errors.errorString") || strings.Contains(out, "database is locked") {
		t.Fatalf("logs (%d): %s", n, out)
	}
}

func TestLook(t *testing.T) {
	big := strings.Repeat("#", int(live.DefaultMax)+1)
	files := []struct {
		name, content string
		state         FileState
		asked         bool
	}{
		{"old", oldConf, FileOld, true},
		{"new", newConf, FileNew, true},
		{"other", oldConf + "# hand\n", FileOther, false},
		{"missing", "", FileUnreadable, false},
		{"empty", "", FileUnreadable, false},
		{"too large", big, FileUnreadable, false},
		{"not regular", "", FileUnreadable, false},
	}
	helpers := []struct {
		name           string
		err            error
		loaded, silent bool
	}{
		{"ok", nil, true, false},
		{"not ready", errors.New("no start marker"), false, false},
		{"unreachable", errUnreachable, false, true},
	}
	for _, f := range files {
		for _, hc := range helpers {
			t.Run(f.name+"/"+hc.name, func(t *testing.T) {
				d, h, _ := setup(t)
				w := &watch{Helper: h}
				d.Helper = w
				h.WaitErrs = []error{hc.err}
				path := d.LivePath()
				switch f.name {
				case "missing", "not regular":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					if f.name == "not regular" {
						if err := syscall.Mkfifo(path, 0o640); err != nil {
							t.Fatal(err)
						}
					}
				default:
					put(t, path, f.content, 0o640, written)
				}
				before := listing(t, d.ConfigDir)
				got := d.Look(t.Context(), sum(oldConf), sum(newConf), 7*time.Second)
				want := Look{File: f.state}
				if f.asked {
					want.Loaded, want.Silent = hc.loaded, hc.silent
				}
				if got.File != want.File || got.Loaded != want.Loaded || got.Silent != want.Silent {
					t.Fatalf("got %+v want %+v", got, want)
				}
				if (len(got.Problems) > 0) != (f.asked && hc.err != nil) {
					t.Fatalf("problems %q", got.Problems)
				}
				calls := h.CallList()
				if !f.asked && len(calls) != 0 {
					t.Fatalf("the helper was asked: %q", calls)
				}
				if f.asked && (!slices.Equal(calls, []string{"wait 7s"}) || !w.since[0].Equal(written)) {
					t.Fatalf("calls %q since %v", calls, w.since)
				}
				if !slices.Equal(listing(t, d.ConfigDir), before) {
					t.Fatal("the folder changed")
				}
			})
		}
	}
	t.Run("empty hashes and default wait", func(t *testing.T) {
		d, h, _ := setup(t)
		if got := d.Look(t.Context(), "", "", 0); got.File != FileOther {
			t.Fatalf("%+v", got)
		}
		if got := d.Look(t.Context(), sum(oldConf), sum(oldConf), 0); got.File != FileNew || !got.Loaded {
			t.Fatalf("new is compared first: %+v", got)
		}
		if calls := h.CallList(); !slices.Equal(calls, []string{"wait " + DefaultRestartWait.String()}) {
			t.Fatalf("calls %q", calls)
		}
	})
}

func TestLookFileChanges(t *testing.T) {
	later := written.Add(time.Hour)
	for _, c := range []struct {
		name  string
		then  []string // the live file's content written during the n-th wait
		state FileState
		load  bool
		asks  int
	}{
		{"to another", []string{"# hand\n"}, FileOther, false, 1},
		{"old to new", []string{newConf}, FileNew, true, 2},
		{"rewritten", []string{oldConf}, FileOld, true, 2},
		{"again and again", []string{newConf, oldConf}, FileOther, false, 2},
		{"gone", []string{""}, FileUnreadable, false, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, h, _ := setup(t)
			put(t, d.LivePath(), oldConf, 0o640, written)
			w := &watch{Helper: h}
			w.during = func(n int) {
				if n <= len(c.then) {
					put(t, d.LivePath(), c.then[n-1], 0o640, later.Add(time.Duration(n)*time.Second))
				}
			}
			d.Helper = w
			got := d.Look(t.Context(), sum(oldConf), sum(newConf), time.Second)
			if got.File != c.state || got.Loaded != c.load || len(w.since) != c.asks {
				t.Fatalf("got %+v after %d asks", got, len(w.since))
			}
			if c.asks == 2 && !w.since[1].Equal(later.Add(time.Second)) {
				t.Fatalf("since %v", w.since)
			}
		})
	}
}

// TestLookChownIsNotAWrite: a change of the file's owner or mode after the
// start moves its change time, not the since asked for.
func TestLookChownIsNotAWrite(t *testing.T) {
	d, h, _ := setup(t)
	put(t, d.LivePath(), oldConf, 0o640, written)
	if err := os.Chmod(d.LivePath(), 0o600); err != nil {
		t.Fatal(err)
	}
	w := &watch{Helper: h}
	d.Helper = w
	if got := d.Look(t.Context(), sum(oldConf), "", time.Second); !got.Loaded || !w.since[0].Equal(written) {
		t.Fatalf("%+v since %v", got, w.since)
	}
}

// repairError checks err is the *Error of a repair that did not finish.
func repairError(t *testing.T, err, kind error, step string) {
	t.Helper()
	var de *Error
	if !errors.As(err, &de) || !errors.Is(err, kind) || de.Step != step || de.Status != store.DeploymentInterrupted {
		t.Fatalf("got %v, want %v at %s", err, kind, step)
	}
}

func TestFinish(t *testing.T) {
	const restarted = "restart:start restart:ok wait-ready:start wait-ready:"
	for _, c := range []struct {
		name, sha     string
		restart, wait error
		kind          error
		step, steps   string
	}{
		{"ok", sum(newConf), nil, nil, nil, "", restarted + "ok"},
		{"wrong hash", sum(oldConf), nil, nil, ErrDrift, StepRead, ""},
		{"restart fails", sum(newConf), errors.New("docker said no"), nil, ErrHelper, StepRestart, "restart:start restart:failed"},
		{"not ready", sum(newConf), nil, errors.New("no marker"), ErrHelper, StepWaitReady, restarted + "failed"},
		{"unreachable", sum(newConf), errUnreachable, nil, ErrHelperUnavailable, StepRestart, "restart:start restart:failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, h, _ := setup(t)
			h.RestartErrs, h.WaitErrs = []error{c.restart}, []error{c.wait}
			put(t, d.LivePath(), newConf, 0o640, written)
			ino, at := stamp(t, d.LivePath())
			got := stepLog(d)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			release := make(chan struct{})
			close(release)
			h.RestartRelease = release
			problems, err := d.Finish(ctx, c.sha)
			if c.kind == nil {
				if err != nil || len(problems) != 0 {
					t.Fatal(problems, err)
				}
			} else {
				repairError(t, err, c.kind, c.step)
				if len(problems) == 0 {
					t.Fatal("no problems")
				}
			}
			if s := strings.Join(*got, " "); s != c.steps {
				t.Fatalf("steps %q", s)
			}
			if i, a := stamp(t, d.LivePath()); i != ino || !a.Equal(at) || readFile(t, d.LivePath()) != newConf {
				t.Fatal("the live file was written")
			}
		})
	}
}

func TestPutBack(t *testing.T) {
	const damaged = "damaged\n"
	const done = "restore:start restore:ok restart:start restart:ok wait-ready:start wait-ready:ok"
	for _, c := range []struct {
		name         string
		conf, data   string // the two copies; "" is none
		live         string // "" is missing
		restart      error
		wait         error
		mark         error
		kind         error
		step, steps  string
		after        string // the live file afterwards; "" is missing
		mode         fs.FileMode
		errorHasText string
	}{
		{name: "from the config folder", conf: oldConf, data: oldConf, live: newConf, steps: done, after: oldConf, mode: 0o604},
		{name: "from the data folder", data: oldConf, live: newConf, steps: done, after: oldConf, mode: 0o604},
		{name: "first copy damaged", conf: damaged, data: oldConf, live: newConf, steps: done, after: oldConf, mode: 0o604},
		{name: "both damaged", conf: damaged, data: damaged, live: newConf, kind: ErrFiles, step: StepRead, after: newConf, mode: 0o604,
			errorHasText: "the backup is not the file it was"},
		{name: "none", live: newConf, kind: ErrNoBackup, step: StepRead, after: newConf, mode: 0o604},
		{name: "live missing", conf: oldConf, data: oldConf, steps: done, after: oldConf, mode: 0o620},
		{name: "live and config copy missing", data: oldConf, steps: done, after: oldConf, mode: 0o640},
		{name: "live other", conf: oldConf, live: "# hand\n", steps: done, after: oldConf, mode: 0o604},
		{name: "restart fails", conf: oldConf, live: newConf, restart: errors.New("docker said no"), kind: ErrHelper, step: StepRestart,
			steps: "restore:start restore:ok restart:start restart:failed", after: oldConf, mode: 0o604},
		{name: "not ready", conf: oldConf, live: newConf, wait: errors.New("no marker"), kind: ErrHelper, step: StepWaitReady,
			steps: "restore:start restore:ok restart:start restart:ok wait-ready:start wait-ready:failed", after: oldConf, mode: 0o604},
		{name: "mark refused", conf: oldConf, live: newConf, mark: errors.New("disk full"), kind: ErrMark, step: StepRestore,
			after: newConf, mode: 0o604},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, h, _ := setup(t)
			h.RestartErrs, h.WaitErrs = []error{c.restart}, []error{c.wait}
			path := d.LivePath()
			if c.live == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				put(t, path, c.live, 0o604, written)
			}
			copies := map[string]string{}
			if c.conf != "" {
				copies[filepath.Join(d.ConfigDir, testBackup)] = c.conf
				put(t, filepath.Join(d.ConfigDir, testBackup), c.conf, 0o620, written)
			}
			if c.data != "" {
				p := filepath.Join(d.DataDir, "backups", testBackup)
				copies[p] = c.data
				put(t, p, c.data, 0o600, written)
			}
			got := stepLog(d)
			var marks []string
			d.Mark = func(mark, backup string) error {
				marks = append(marks, mark+" "+backup)
				*got = append(*got, "mark")
				return c.mark
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			problems, err := d.PutBack(ctx, store.Deployment{ID: testID, Backup: testBackup}, sum(oldConf))
			if c.kind == nil {
				if err != nil || len(problems) != 0 {
					t.Fatal(problems, err)
				}
			} else {
				repairError(t, err, c.kind, c.step)
				if len(problems) == 0 || !strings.Contains(err.Error(), c.errorHasText) {
					t.Fatal(problems, err)
				}
			}
			wantSteps := c.steps
			if c.steps != "" {
				wantSteps = "mark " + c.steps
			} else if c.mark != nil {
				wantSteps = "mark"
			}
			if s := strings.Join(*got, " "); s != wantSteps {
				t.Fatalf("steps %q", s)
			}
			if wantSteps != "" && !slices.Equal(marks, []string{MarkRestore + " " + testBackup}) {
				t.Fatalf("marks %q", marks)
			}
			if readFile(t, path) != c.after {
				t.Fatalf("live %q", readFile(t, path))
			}
			fi, err := os.Stat(path)
			if err != nil || fi.Mode().Perm() != c.mode {
				t.Fatal(fi.Mode(), err)
			}
			for p, content := range copies {
				bfi, err := os.Stat(p)
				if err != nil || readFile(t, p) != content || os.SameFile(fi, bfi) {
					t.Fatalf("backup %s changed, gone or linked to the live file: %v", p, err)
				}
			}
			for _, l := range listing(t, d.ConfigDir) {
				if strings.HasPrefix(l, ".mooring-") {
					t.Fatalf("leftover %s", l)
				}
			}
		})
	}
	t.Run("no backup name", func(t *testing.T) {
		d, h, _ := setup(t)
		_, err := d.PutBack(t.Context(), store.Deployment{ID: testID}, sum(oldConf))
		repairError(t, err, ErrNoBackup, StepRead)
		if len(h.CallList()) != 0 {
			t.Fatal("the helper was asked")
		}
	})
}

func TestRepairMasks(t *testing.T) {
	// A secret on a line of its own has no keyword to be masked by.
	leak := errors.New("boom\n" + oldSecret + "\n" + newSecret)
	d, h, logs := setup(t)
	put(t, d.LivePath(), newConf, 0o640, written)
	put(t, filepath.Join(d.ConfigDir, testBackup), oldConf, 0o640, written)
	dep := store.Deployment{ID: testID, Backup: testBackup}
	check := func(what string, problems []string, err error, secrets ...string) {
		t.Helper()
		text := strings.Join(problems, "\n") + logs.String()
		if err != nil {
			text += err.Error()
		}
		if !strings.Contains(text, "boom") {
			t.Fatalf("%s: the helper's text is missing: %q", what, text)
		}
		for _, s := range secrets {
			if strings.Contains(text, s) {
				t.Errorf("%s shows a secret: %q", what, text)
			}
		}
	}
	liveOnly := errors.New("boom\n" + newSecret)
	h.WaitErrs = []error{liveOnly, liveOnly, leak}
	check("look", d.Look(t.Context(), sum(oldConf), sum(newConf), time.Second).Problems, nil, newSecret)
	problems, err := d.Finish(t.Context(), sum(newConf))
	check("finish", problems, err, newSecret)
	problems, err = d.PutBack(t.Context(), dep, sum(oldConf))
	check("put back", problems, err, oldSecret, newSecret)
	d.Mark = func(string, string) error { return leak }
	problems, err = d.PutBack(t.Context(), dep, sum(oldConf))
	check("refused mark", problems, err, oldSecret)
}
