package deploy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/deploy/deploytest"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

const (
	oldSecret = "OldSecretValue1=="
	newSecret = "NewSecretValue2"
	oldConf   = "key k {\n\tsecret \"" + oldSecret + "\";\n}\n"
	newConf   = "key k {\n\tsecret " + newSecret + ";\n}\n"
	testID    = "0192f0a1-b2c3-7d4e-8f90-123456789abc"
)

// setup is a config folder with dhcpd.conf (oldConf, 0640), a data folder
// and a Deployer on a scripted helper.
func setup(t *testing.T) (*Deployer, *deploytest.Helper, *bytes.Buffer) {
	t.Helper()
	root := t.TempDir()
	cfg := filepath.Join(root, "config")
	if err := os.Mkdir(cfg, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "dhcpd.conf"), []byte(oldConf), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(cfg, "dhcpd.conf"), 0o640); err != nil {
		t.Fatal(err)
	}
	h := &deploytest.Helper{Dir: cfg, Live: "dhcpd.conf"}
	var logs bytes.Buffer
	d := &Deployer{ConfigDir: cfg, LiveName: "dhcpd.conf", DataDir: filepath.Join(root, "data"), Helper: h,
		Log: slog.New(slog.NewJSONHandler(&logs, nil))}
	return d, h, &logs
}

// listing is the config folder's entries as "name mode".
func listing(t *testing.T, dir string) []string {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range es {
		fi, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e.Name()+" "+fi.Mode().Perm().String())
	}
	return out
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var backupName = regexp.MustCompile(`^dhcpd\.conf\.mooring-\d{8}T\d{6}Z-56789abc$`)

func TestInstallApplied(t *testing.T) {
	d, h, _ := setup(t)
	live := filepath.Join(d.ConfigDir, "dhcpd.conf")
	before, err := os.Stat(live)
	if err != nil {
		t.Fatal(err)
	}
	res, err := install(d)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != store.DeploymentApplied || !backupName.MatchString(res.Backup) {
		t.Fatalf("result %+v", res)
	}
	if got := readFile(t, live); got != newConf {
		t.Fatalf("live %q", got)
	}
	after, err := os.Stat(live)
	if err != nil {
		t.Fatal(err)
	}
	so, sn := before.Sys().(*syscall.Stat_t), after.Sys().(*syscall.Stat_t)
	if after.Mode().Perm() != 0o640 || so.Uid != sn.Uid || so.Gid != sn.Gid {
		t.Fatalf("live mode %v uid %d gid %d, was %d %d", after.Mode(), sn.Uid, sn.Gid, so.Uid, so.Gid)
	}
	bk := filepath.Join(d.ConfigDir, res.Backup)
	if readFile(t, bk) != oldConf {
		t.Fatal("backup is not the old live file")
	}
	if fi, _ := os.Stat(bk); fi.Mode().Perm() != 0o640 {
		t.Fatalf("backup mode %v", fi.Mode())
	}
	dbk := filepath.Join(d.DataDir, "backups", res.Backup)
	if readFile(t, dbk) != oldConf {
		t.Fatal("data backup is not the old live file")
	}
	if fi, _ := os.Stat(dbk); fi.Mode().Perm() != 0o600 {
		t.Fatalf("data backup mode %v", fi.Mode())
	}
	if want := []string{"dhcpd.conf -rw-r-----", res.Backup + " -rw-r-----"}; !slices.Equal(listing(t, d.ConfigDir), want) {
		t.Fatalf("folder %v, want %v", listing(t, d.ConfigDir), want)
	}
	calls := h.CallList()
	if len(calls) != 3 || !regexp.MustCompile(`^test \.mooring-test-[0-9a-f]{16}\.conf$`).MatchString(calls[0]) ||
		calls[1] != "restart" || calls[2] != "wait 30s" {
		t.Fatalf("calls %v", calls)
	}
	if string(h.Tested[0]) != newConf || h.TestModes[0] != 0o600 {
		t.Fatalf("test file %q mode %v", h.Tested[0], h.TestModes[0])
	}
	if string(h.LiveAtRestart[0]) != newConf {
		t.Fatal("restart before the install")
	}
}

// TestInstallFailuresLeaveFolder: every failure kind leaves no test or
// temp file; a failure before the install leaves the folder as it was, one
// after it leaves only the backup and the old live file.
func TestInstallFailuresLeaveFolder(t *testing.T) {
	waitErr := &HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: "dhcpd exited\n"}
	for _, c := range []struct {
		name     string
		script   func(*Deployer, *deploytest.Helper)
		status   store.DeploymentStatus
		is       error
		calls    []string
		contains []string
	}{
		{"test refused", func(_ *Deployer, h *deploytest.Helper) {
			h.TestResp = helperproto.Response{RC: 1, Output: "line 3: bad\n"}
		}, store.DeploymentFailed, ErrTestFailed, []string{"test"}, []string{"test"}},
		{"test not run", func(_ *Deployer, h *deploytest.Helper) {
			h.TestResp = helperproto.Response{RC: helperproto.RCNotRun, Output: "refused: busy\n"}
		}, store.DeploymentFailed, ErrHelper, []string{"test"}, []string{"test"}},
		{"helper down", func(_ *Deployer, h *deploytest.Helper) {
			h.TestErr = &net.OpError{Op: "dial", Net: "unix", Err: syscall.ENOENT}
		}, store.DeploymentFailed, ErrHelperUnavailable, []string{"test"}, []string{"test"}},
		{"backup fails", func(d *Deployer, _ *deploytest.Helper) {
			if err := os.WriteFile(d.DataDir, nil, 0o600); err != nil { // not a folder
				panic(err)
			}
		}, store.DeploymentFailed, ErrFiles, []string{"test"}, []string{"backup"}},
		{"restart fails", func(_ *Deployer, h *deploytest.Helper) {
			h.RestartErrs = []error{errors.New("docker said no")}
		}, store.DeploymentRestored, ErrHelper, []string{"test", "restart", "restart", "wait 30s"}, []string{"restart", "docker said no"}},
		{"wait fails", func(_ *Deployer, h *deploytest.Helper) {
			h.WaitErrs = []error{waitErr}
		}, store.DeploymentRestored, ErrHelper, []string{"test", "restart", "wait 30s", "restart", "wait 30s"}, []string{"wait-ready", "dhcpd exited"}},
		{"restore fails", func(_ *Deployer, h *deploytest.Helper) {
			h.WaitErrs = []error{waitErr, errors.New("still down")}
		}, store.DeploymentRestoreFailed, ErrHelper, []string{"test", "restart", "wait 30s", "restart", "wait 30s"},
			[]string{"wait-ready", "dhcpd exited", "restore", "still down"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, h, logs := setup(t)
			c.script(d, h)
			before := listing(t, d.ConfigDir)
			res, err := install(d)
			var de *Error
			if !errors.As(err, &de) || de.Status != c.status || res.Status != c.status || !errors.Is(err, c.is) {
				t.Fatalf("got %+v, %v (%T); want %s, %v", res, err, err, c.status, c.is)
			}
			for _, s := range c.contains {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q lacks %q", err, s)
				}
			}
			if c.is != ErrTestFailed && errors.Is(err, ErrTestFailed) {
				t.Error("a helper failure reads as dhcpd refusing the file")
			}
			calls := h.CallList()
			for i := range calls {
				calls[i], _, _ = strings.Cut(calls[i], " .mooring")
			}
			if !slices.Equal(calls, c.calls) {
				t.Errorf("calls %v, want %v", calls, c.calls)
			}
			after := listing(t, d.ConfigDir)
			if c.status == store.DeploymentFailed {
				if !slices.Equal(after, before) || res.Backup != "" {
					t.Fatalf("folder %v, want %v (backup %q)", after, before, res.Backup)
				}
			} else if want := append(slices.Clone(before), res.Backup+" -rw-r-----"); !slices.Equal(after, want) {
				t.Fatalf("folder %v, want %v", after, want)
			}
			if c.status == store.DeploymentRestored || c.status == store.DeploymentRestoreFailed {
				if string(h.LiveAtRestart[1]) != oldConf {
					t.Fatal("second restart not on the restored file")
				}
				if !strings.Contains(logs.String(), `"level":"WARN"`) {
					t.Fatalf("no WARN for %s: %s", c.status, logs)
				}
			}
			if got := readFile(t, filepath.Join(d.ConfigDir, "dhcpd.conf")); got != oldConf {
				t.Fatalf("live %q", got)
			}
		})
	}
}

// TestInstallMasksSecrets: a secret value on a line of its own (no secret
// keyword) is masked in problems, errors and logs, for both the new and the
// old file's secrets.
func TestInstallMasksSecrets(t *testing.T) {
	out := "line 2: secret \"" + newSecret + "\" bad\n" + newSecret + "\n\t" + oldSecret + "\n"
	check := func(t *testing.T, res Result, err error, logs string) {
		t.Helper()
		all := strings.Join(res.Problems, "\n") + "\n" + err.Error() + "\n" + logs
		if strings.Contains(all, newSecret) || strings.Contains(all, oldSecret) || strings.Contains(all, "NewSecret") {
			t.Fatalf("secret in output: %s", all)
		}
		if !strings.Contains(strings.Join(res.Problems, "\n"), "[REDACTED]") {
			t.Fatalf("problems %q not masked", res.Problems)
		}
	}
	t.Run("test", func(t *testing.T) {
		d, h, logs := setup(t)
		h.TestResp = helperproto.Response{RC: 1, Output: out}
		res, err := install(d)
		check(t, res, err, logs.String())
	})
	t.Run("wait", func(t *testing.T) {
		d, h, logs := setup(t)
		h.WaitErrs = []error{&HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: out},
			&HelperError{Op: helperproto.OpWaitReady, RC: helperproto.RCNotRun, Output: oldSecret}}
		res, err := install(d)
		check(t, res, err, logs.String())
	})
}

func TestMaskLiteral(t *testing.T) {
	got := Mask("a\n"+newSecret+"\nsecret \"x\";\n", []string{newSecret, ""})
	if strings.Contains(got, newSecret) || !strings.Contains(got, "[REDACTED]") || !strings.Contains(got, "a\n") {
		t.Fatalf("Mask = %q", got)
	}
	if s := Secrets([]byte(oldConf + newConf)); !slices.Contains(s, oldSecret) || !slices.Contains(s, newSecret) {
		t.Fatalf("Secrets = %q", s)
	}
}

// Secrets finds a key whatever stands around it: what it misses is shown.
func TestSecretsHardCases(t *testing.T) {
	const v, w = "QUJDREVGR0g=", "SUpLTE1OT1A="
	open := "option domain-name \"x;\n" // an unterminated string: the lexer refuses the file
	for name, tc := range map[string]struct {
		in   string
		want []string
	}{
		"comment before the value":           {"key k {\n secret # new\n  " + v + ";\n};\n", []string{v}},
		"the same, does not lex":             {"key k {\n secret # new\n  " + v + ";\n};\n" + open, []string{v}},
		"two comments, quoted, does not lex": {"secret # a\n # b\n \"" + v + "\";\n" + open, []string{v}},
		"in two parts":                       {"secret " + v + " " + w + ";", []string{v, w}},
		"in two parts, does not lex":         {"secret " + v + " " + w + ";\n" + open, []string{v, w}},
		"inside a string left open":          {open + "secret # new\n " + v + ";\noption domain-name \"y;\n", []string{v}},
	} {
		got := Mask(tc.in, Secrets([]byte(tc.in)))
		for _, s := range tc.want {
			if strings.Contains(got, s) {
				t.Errorf("%s: shown: %q", name, got)
			}
		}
	}
	// A word after "secret" in a comment of a sound file is no key.
	if got := Secrets([]byte("# the secret for dhcp\nauthoritative;\n")); len(got) != 0 {
		t.Errorf("comment: %q", got)
	}
}

func TestDeployInterruptedOnStart(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now().UTC()
	run, err := st.DeploymentCreate(ctx, store.Deployment{RevisionID: "r2", Status: store.DeploymentRunning, RenderedSHA256: "bb", Started: now})
	if err != nil {
		t.Fatal(err)
	}
	done, err := st.DeploymentCreate(ctx, store.Deployment{RevisionID: "r1", Status: store.DeploymentApplied, RenderedSHA256: "aa",
		Started: now.Add(-time.Hour), Finished: now.Add(-time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	n, err := MarkInterrupted(ctx, st, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil || n != 1 {
		t.Fatalf("MarkInterrupted = %d, %v", n, err)
	}
	got, err := st.DeploymentGet(ctx, run.ID)
	if err != nil || got.Status != store.DeploymentInterrupted || got.Finished.IsZero() {
		t.Fatalf("running row %+v, %v", got, err)
	}
	if got, _ := st.DeploymentGet(ctx, done.ID); got.Status != store.DeploymentApplied || !got.Finished.Equal(done.Finished) {
		t.Fatalf("applied row changed: %+v", got)
	}
	var line map[string]any
	if err := json.Unmarshal(logs.Bytes(), &line); err != nil || line["level"] != "WARN" || line["deployment"] != run.ID || line["revision"] != "r2" {
		t.Fatalf("log %s (%v)", logs.String(), err)
	}
	if msg, _ := line["msg"].(string); !strings.Contains(msg, "check that the target container runs (docker inspect) and GET /v1/live") {
		t.Fatalf("WARN does not say what to check: %q", msg)
	}
	if n, err := MarkInterrupted(ctx, st, slog.New(slog.NewJSONHandler(&logs, nil))); n != 0 || err != nil {
		t.Fatalf("second MarkInterrupted = %d, %v", n, err)
	}
}

// fakeHelperSocket answers each connection on a Unix socket with the next
// canned response and records the requests.
func fakeHelperSocket(t *testing.T, resps ...helperproto.Response) (string, *[]helperproto.Request) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "h.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	var reqs []helperproto.Request
	go func() {
		for _, r := range resps {
			c, err := l.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			var req helperproto.Request
			_ = json.Unmarshal(line, &req)
			reqs = append(reqs, req)
			b, _ := json.Marshal(r)
			c.Write(append(b, '\n'))
			c.Close()
		}
	}()
	return sock, &reqs
}

func TestSocketHelper(t *testing.T) {
	ctx := context.Background()
	at := "2026-11-29T12:00:00.123456789Z"
	sock, reqs := fakeHelperSocket(t,
		helperproto.Response{RC: 1, Output: "bad"},
		helperproto.Response{OK: true, Time: at},
		helperproto.Response{RC: helperproto.RCNotRun, Output: "restarting\nlog"},
		helperproto.Response{OK: true},
		helperproto.Response{RC: helperproto.RCNotRun, Output: "refused: busy"},
	)
	h := &SocketHelper{Socket: sock}
	if r, err := h.Test(ctx, ".mooring-test-0123456789abcdef.conf"); err != nil || r.OK || r.RC != 1 {
		t.Fatalf("Test = %+v, %v", r, err)
	}
	since, err := h.Restart(ctx)
	if err != nil || since.Format(time.RFC3339Nano) != at {
		t.Fatalf("Restart = %v, %v", since, err)
	}
	err = h.WaitReady(ctx, since, 1500*time.Millisecond)
	var he *HelperError
	if !errors.As(err, &he) || he.Op != helperproto.OpWaitReady || he.Output != "restarting\nlog" {
		t.Fatalf("WaitReady = %v", err)
	}
	if err := h.WaitReady(ctx, since, 30*time.Second); err != nil {
		t.Fatalf("WaitReady ok = %v", err)
	}
	if _, err := h.Restart(ctx); !errors.As(err, &he) || he.Op != helperproto.OpRestart {
		t.Fatalf("Restart refused = %v", err)
	}
	r := *reqs
	if len(r) != 5 || r[0].Op != "test" || r[1].Op != "restart" || r[2].Op != "wait-ready" || r[2].Since != at || r[2].TimeoutS != 2 || r[3].TimeoutS != 30 {
		t.Fatalf("requests %+v", r)
	}
}

// TestSocketHelperTimeouts: the restart call outlives the stop plus the
// helper's whole budget, the wait call the wait plus the settle window.
func TestSocketHelperTimeouts(t *testing.T) {
	h := &SocketHelper{}
	if got, min := h.restartTimeout(), 10*time.Second+60*time.Second+2*time.Second; got <= min {
		t.Fatalf("default restart timeout %v, want > %v", got, min)
	}
	h = &SocketHelper{StopTimeout: 120 * time.Second, HelperTimeout: 90 * time.Second, Settle: 5 * time.Second}
	if got, min := h.restartTimeout(), 215*time.Second; got <= min {
		t.Fatalf("restart timeout %v, want > %v", got, min)
	}
	if got, min := h.waitTimeout(30*time.Second), 35*time.Second; got <= min {
		t.Fatalf("wait timeout %v, want > %v", got, min)
	}
	if got := (&SocketHelper{}).waitTimeout(30 * time.Second); got <= 32*time.Second {
		t.Fatalf("default wait timeout %v", got)
	}
}

// install runs d.Install of newConf over the drift-checked oldConf.
func install(d *Deployer) (Result, error) {
	sum := sha256.Sum256([]byte(oldConf))
	return d.Install(context.Background(), Request{ID: testID, LiveSHA256: hex.EncodeToString(sum[:]), Rendered: []byte(newConf)})
}

// hookFail makes the n-th call (from 1) of the hooked function whose path
// contains sub fail, restoring the hooks after the test.
func hookFail(t *testing.T, sub string, n int) {
	t.Helper()
	oldRename, oldRemove, oldNew := osRename, osRemove, newFile
	t.Cleanup(func() { osRename, osRemove, newFile = oldRename, oldRemove, oldNew })
	calls := 0
	hit := func(p string) bool {
		if !strings.Contains(p, sub) {
			return false
		}
		calls++
		return calls == n
	}
	osRename = func(a, b string) error {
		if hit("rename:" + a) {
			return errors.New("injected rename failure")
		}
		return oldRename(a, b)
	}
	osRemove = func(p string) error {
		if hit("remove:" + p) {
			return errors.New("injected remove failure")
		}
		return oldRemove(p)
	}
	newFile = func(p string, b []byte, m os.FileMode, u, g int) error {
		if hit("write:" + p) {
			return errors.New("injected write failure")
		}
		return oldNew(p, b, m, u, g)
	}
}

// TestInstallFileFailures: a failed temp write or rename at install
// changes nothing; a failed rename at restore is restore_failed; a failed
// test-file delete after a refused test is reported.
func TestInstallFileFailures(t *testing.T) {
	for _, c := range []struct {
		name, sub string
		n         int
		wait      []error
		status    store.DeploymentStatus
		live      string
		contains  []string
	}{
		{"temp write", "write:", 2 + 0, nil, store.DeploymentFailed, oldConf, []string{"install", "injected write failure"}},
		{"install rename", "rename:", 1, nil, store.DeploymentFailed, oldConf, []string{"install", "injected rename failure"}},
		{"restore rename", "rename:", 2, []error{errors.New("down")}, store.DeploymentRestoreFailed, newConf,
			[]string{"wait-ready: down", "restore failed at install", "injected rename failure"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, h, _ := setup(t)
			h.WaitErrs = c.wait
			sub := c.sub
			if c.name == "temp write" {
				sub = "write:" + filepath.Join(d.ConfigDir, ".mooring-tmp-")
				c.n = 1
			}
			hookFail(t, sub, c.n)
			res, err := install(d)
			var de *Error
			if !errors.As(err, &de) || res.Status != c.status {
				t.Fatalf("got %+v, %v", res, err)
			}
			for _, s := range c.contains {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q lacks %q", err, s)
				}
			}
			if got := readFile(t, filepath.Join(d.ConfigDir, "dhcpd.conf")); got != c.live {
				t.Fatalf("live %q", got)
			}
			for _, l := range listing(t, d.ConfigDir) {
				if strings.HasPrefix(l, ".mooring-") {
					t.Fatalf("leftover %s", l)
				}
			}
		})
	}
	t.Run("test file delete", func(t *testing.T) {
		d, h, _ := setup(t)
		h.TestResp = helperproto.Response{RC: 1, Output: "bad\n"}
		hookFail(t, "remove:"+filepath.Join(d.ConfigDir, ".mooring-test-"), 1)
		res, err := install(d)
		if !errors.Is(err, ErrTestFailed) || !strings.Contains(err.Error(), "remove the test file") ||
			!strings.Contains(strings.Join(res.Problems, "\n"), "remove the test file") {
			t.Fatalf("got %+v, %v", res, err)
		}
	})
}

// TestInstallDriftSinceCheck: a live file edited after the caller's drift
// check is refused before anything is written.
func TestInstallDriftSinceCheck(t *testing.T) {
	d, h, _ := setup(t)
	if err := os.WriteFile(filepath.Join(d.ConfigDir, "dhcpd.conf"), []byte(oldConf+"# hand\n"), 0o640); err != nil {
		t.Fatal(err)
	}
	before := listing(t, d.ConfigDir)
	res, err := install(d)
	if !errors.Is(err, ErrDrift) || res.Status != store.DeploymentFailed {
		t.Fatalf("got %+v, %v", res, err)
	}
	if len(h.CallList()) != 0 || !slices.Equal(listing(t, d.ConfigDir), before) {
		t.Fatal("drift since the check still ran steps")
	}
}

func TestCleanLeftovers(t *testing.T) {
	d, _, _ := setup(t)
	keep := []string{"dhcpd.conf", "dhcpd.conf.mooring-20261129T120000Z-56789abc", "notes.txt",
		".mooring-test-0123456789abcdef.conf.bak", ".mooring-test-0123.conf", ".mooring-tmp-xyz"}
	gone := []string{".mooring-test-0123456789abcdef.conf", ".mooring-tmp-fedcba9876543210"}
	for _, n := range append(slices.Clone(keep[1:]), gone...) {
		if err := os.WriteFile(filepath.Join(d.ConfigDir, n), []byte(oldConf), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var logs bytes.Buffer
	n, err := CleanLeftovers(d.ConfigDir, slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil || n != 2 {
		t.Fatalf("CleanLeftovers = %d, %v", n, err)
	}
	var names []string
	for _, l := range listing(t, d.ConfigDir) {
		names = append(names, strings.Fields(l)[0])
	}
	slices.Sort(keep)
	if !slices.Equal(names, keep) {
		t.Fatalf("left %v, want %v", names, keep)
	}
	if strings.Count(logs.String(), `"level":"WARN"`) != 2 || strings.Contains(logs.String(), oldSecret) {
		t.Fatalf("logs %s", logs.String())
	}
}

// TestBackupNamesDistinctInOneSecond: two deployments whose UUIDv7 ids
// share the timestamp prefix (same millisecond, so the same second) get
// distinct backup names, named by the random tail.
func TestBackupNamesDistinctInOneSecond(t *testing.T) {
	d, _, _ := setup(t)
	ctx := context.Background()
	sum := func(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
	r1, err := d.Install(ctx, Request{ID: "0192f0a1-b2c3-7d4e-8f90-123456789abc", LiveSHA256: sum(oldConf), Rendered: []byte(newConf)})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := d.Install(ctx, Request{ID: "0192f0a1-b2c3-7d4e-8f90-fedcba987654", LiveSHA256: sum(newConf), Rendered: []byte(oldConf)})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Backup == r2.Backup || !strings.HasSuffix(r1.Backup, "-56789abc") || !strings.HasSuffix(r2.Backup, "-ba987654") {
		t.Fatalf("backups %q, %q", r1.Backup, r2.Backup)
	}
	if readFile(t, filepath.Join(d.ConfigDir, r1.Backup)) != oldConf || readFile(t, filepath.Join(d.ConfigDir, r2.Backup)) != newConf {
		t.Fatal("a backup was overwritten")
	}
}

func TestSocketHelperDDNSLog(t *testing.T) {
	ctx := context.Background()
	lines := []helperproto.LogLine{{Time: "2026-11-29T12:00:01Z", Line: "Unable to add forward map from a. to 10.0.0.1: secret c2VjcmV0 timed out"}}
	sock, reqs := fakeHelperSocket(t,
		helperproto.Response{OK: true, Lines: lines, Total: 7, Truncated: true},
		helperproto.Response{RC: helperproto.RCNotRun, Output: "refused: ddns-log since is in the future"},
		helperproto.Response{RC: helperproto.RCNotRun, Output: "refused: helper busy: another request runs; ddns-log does not wait"},
	)
	h := &SocketHelper{Socket: sock}
	since := time.Date(2026, 11, 29, 12, 0, 0, 5, time.FixedZone("x", 3600))
	got, err := h.DDNSLog(ctx, since)
	if err != nil || !got.Truncated || got.Total != 7 || len(got.Lines) != 1 || got.Lines[0].Time != lines[0].Time || strings.Contains(got.Lines[0].Line, "c2VjcmV0") {
		t.Fatalf("DDNSLog = %+v, %v", got, err)
	}
	var he *HelperError
	if _, err := h.DDNSLog(ctx, since); !errors.As(err, &he) || he.Op != helperproto.OpDDNSLog || !strings.Contains(he.Output, "future") || IsBusy(err) {
		t.Fatalf("refused DDNSLog = %v", err)
	}
	if _, err := h.DDNSLog(ctx, since); !IsBusy(err) {
		t.Fatalf("busy DDNSLog = %v, want IsBusy", err)
	}
	r := *reqs
	if len(r) != 3 || r[0].Op != "ddns-log" || r[0].Since != "2026-11-29T11:00:00.000000005Z" || r[0].Name != "" || r[0].TimeoutS != 0 {
		t.Fatalf("requests %+v", r)
	}
}

// stepLog collects OnStep calls as "step:state".
func stepLog(d *Deployer) *[]string {
	var got []string
	d.OnStep = func(step, state string) { got = append(got, step+":"+state) }
	return &got
}

func TestInstallStepsApplied(t *testing.T) {
	d, _, _ := setup(t)
	got := stepLog(d)
	if res, err := install(d); err != nil || res.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", res, err)
	}
	want := "test:start test:ok backup:start backup:ok install:start install:ok restart:start restart:ok wait-ready:start wait-ready:ok"
	if s := strings.Join(*got, " "); s != want {
		t.Fatalf("steps %q", s)
	}
}

func TestInstallStepsTestFails(t *testing.T) {
	d, h, _ := setup(t)
	h.TestResp = helperproto.Response{RC: 1, Output: "line 3: bad\n"}
	got := stepLog(d)
	if _, err := install(d); err == nil {
		t.Fatal("no error")
	}
	if s := strings.Join(*got, " "); s != "test:start test:failed" {
		t.Fatalf("steps %q", s)
	}
}

func TestInstallStepsRestartFailsRestores(t *testing.T) {
	d, h, _ := setup(t)
	h.RestartErrs = []error{errors.New("docker said no")}
	got := stepLog(d)
	if res, err := install(d); err == nil || res.Status != store.DeploymentRestored {
		t.Fatalf("%+v %v", res, err)
	}
	want := "test:start test:ok backup:start backup:ok install:start install:ok restart:start restart:failed restore:start restore:ok"
	if s := strings.Join(*got, " "); s != want {
		t.Fatalf("steps %q", s)
	}
}

func TestInstallNoOnStep(t *testing.T) {
	d, _, _ := setup(t)
	if res, err := install(d); err != nil || res.Status != store.DeploymentApplied {
		t.Fatalf("%+v %v", res, err)
	}
}
