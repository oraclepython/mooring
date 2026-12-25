// Package deploy installs a rendered dhcpd.conf on the target: dhcpd -t
// through the helper, a backup, an atomic install, a restart and a wait for
// the start marker, and a restore of the backup when the new file does not
// come up (architecture §9.1 steps 3 to 6 and 8). It is target-agnostic and
// knows nothing of drafts or HTTP: callers hand it the bytes to install.
package deploy

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/conf/lexer"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// Helper is the target's helper: it tests a file in the config folder,
// restarts dhcpd, waits for it to come up and reads its DDNS failures.
type Helper interface {
	// Test runs dhcpd -t on the file name in the config folder.
	Test(ctx context.Context, name string) (helperproto.Response, error)
	// Restart restarts dhcpd and returns the helper's time taken just
	// before the restart.
	Restart(ctx context.Context) (time.Time, error)
	// WaitReady waits up to timeout for dhcpd's start marker after since.
	WaitReady(ctx context.Context, since time.Time, timeout time.Duration) error
	// DDNSLog returns the helper's OK answer to a ddns-log after since
	// (within helperproto.DDNSWindow, not in the future): the newest
	// helperproto.MaxDDNSLines DDNS failure lines in time order, masked,
	// their Total, and Truncated when the scan hit its cap. A helper that
	// is busy refuses at once (IsBusy).
	DDNSLog(ctx context.Context, since time.Time) (helperproto.Response, error)
}

// Deployer installs renderings into ConfigDir/LiveName.
type Deployer struct {
	// ConfigDir is the target's config folder as the API sees it.
	ConfigDir string
	// LiveName is the live file's name in ConfigDir (dhcpd.conf).
	LiveName string
	// DataDir is the API's data volume; backups are copied to
	// DataDir/backups.
	DataDir string
	// Helper runs dhcpd -t, the restart and the wait.
	Helper Helper
	// RestartWait is the wait for the start marker; 0 means
	// DefaultRestartWait.
	RestartWait time.Duration
	// Log, when set, gets a WARN line for every restore and failed
	// restore; never a secret.
	Log *slog.Logger
	// OnStep, when set, is told each step as it starts and ends: state is
	// StepStart, StepOK or StepFailed. It must not block.
	OnStep func(step, state string)
	// Mark, when set, stores a mark (MarkInstall, MarkRestore) durably
	// before the action it names; backup is the backup's name.
	Mark func(mark, backup string) error
}

// The marks of an Install, told to Deployer.Mark before the action they name.
const (
	MarkInstall = "install" // the live file is about to be replaced
	MarkRestore = "restore" // the old file is about to be put back
)

// mark tells Mark, when set.
func (d *Deployer) mark(mark, backup string) error {
	if d.Mark == nil {
		return nil
	}
	return d.Mark(mark, backup)
}

// Step tells OnStep, when set, that step is in state.
func (d *Deployer) Step(step, state string) {
	if d.OnStep != nil {
		d.OnStep(step, state)
	}
}

// Result is how an Install ended.
type Result struct {
	// Status is DeploymentApplied, DeploymentFailed, DeploymentRestored
	// or DeploymentRestoreFailed.
	Status store.DeploymentStatus
	// Backup is the backup's name, empty when none was made.
	Backup string
	// Problems are the first problem lines of the failed step,
	// secret-masked.
	Problems []string
}

// DefaultRestartWait is the wait for dhcpd's start marker when
// Deployer.RestartWait is 0 (MOORING_RESTART_WAIT_S).
const DefaultRestartWait = 30 * time.Second

// maxProblems caps the problem lines kept from one failure.
const maxProblems = 20

// The steps an Error names.
const (
	// StepRead reads the live file before the test.
	StepRead = "read"
	// StepTest writes the test file, runs dhcpd -t and removes the file.
	StepTest = "test"
	// StepBackup copies the live file next to it and into the data volume.
	StepBackup = "backup"
	// StepInstall writes a temp file and renames it over the live file.
	StepInstall = "install"
	// StepRestart restarts dhcpd.
	StepRestart = "restart"
	// StepWaitReady waits for dhcpd's start marker.
	StepWaitReady = "wait-ready"
	// StepRestore puts the old file back after a failed install, restart
	// or wait.
	StepRestore = "restore"
	// StepRecord records the deployment in the draft (the pipeline's step).
	StepRecord = "record"
)

// The states of a step, as OnStep reports them.
const (
	StepStart  = "start"
	StepOK     = "ok"
	StepFailed = "failed"
)

// Kinds of failure; an *Error matches one of them with errors.Is.
var (
	// ErrTestFailed is dhcpd -t refusing the rendering: nothing changed.
	ErrTestFailed = errors.New("deploy: dhcpd -t refused the file")
	// ErrHelperUnavailable is a helper that could not be reached.
	ErrHelperUnavailable = errors.New("deploy: helper unavailable")
	// ErrHelper is a helper operation that failed or did not run.
	ErrHelper = errors.New("deploy: helper operation failed")
	// ErrDrift is a live file that changed since the caller's drift check
	// (Request.LiveSHA256): nothing changed.
	ErrDrift = errors.New("deploy: the live file changed since the drift check")
	// ErrFiles is a file operation in the config or data folder failing.
	ErrFiles = errors.New("deploy: file operation failed")
	// ErrMark is a mark that could not be stored: nothing changed.
	ErrMark = errors.New("deploy: the deployment's progress could not be stored")
)

// Error is a failed Install, Finish or PutBack. Status is DeploymentFailed
// for an Install that failed before the live file changed, else
// DeploymentRestored or DeploymentRestoreFailed; a repair's is
// DeploymentInterrupted. Its text names the failed step and, for a
// failed restore, the restore's step too; it never holds a secret.
type Error struct {
	// Step is the step that failed.
	Step string
	// Status is how the deployment ended.
	Status store.DeploymentStatus
	// Err is the step's failure, secret-masked.
	Err error
	// RestoreStep and RestoreErr are the restore's failed step and
	// failure (DeploymentRestoreFailed only), secret-masked.
	RestoreStep string
	RestoreErr  error
}

// Error names the step, the failure and how the deployment ended.
func (e *Error) Error() string {
	s := "deploy: " + e.Step + ": " + e.Err.Error()
	switch e.Status {
	case store.DeploymentRestored:
		s += "; the previous file was restored and dhcpd came up on it"
	case store.DeploymentRestoreFailed:
		s += "; restore failed at " + e.RestoreStep + ": " + e.RestoreErr.Error()
	}
	return s
}

// Unwrap returns the step's failure and the restore's.
func (e *Error) Unwrap() []error {
	if e.RestoreErr != nil {
		return []error{e.Err, e.RestoreErr}
	}
	return []error{e.Err}
}

// stepError is a masked failure of one kind (ErrTestFailed, ...).
type stepError struct {
	kind error
	msg  string
}

func (e *stepError) Error() string { return e.msg }
func (e *stepError) Unwrap() error { return e.kind }

// HelperError is a helper answer that is not OK for an operation other
// than test (whose answer Helper.Test returns as is). Output is the
// helper's masked output.
type HelperError struct {
	// Op is the helperproto operation.
	Op string
	// RC is the answer's RC (helperproto.RCNotRun when nothing ran).
	RC int
	// Output is the helper's output, masked by helperproto.Mask.
	Output string
}

// Error names the operation and the first line of its output.
func (e *HelperError) Error() string {
	first, _, _ := strings.Cut(strings.TrimSpace(e.Output), "\n")
	if first == "" {
		return "helper " + e.Op + " failed"
	}
	return "helper " + e.Op + " failed: " + first
}

// LivePath is ConfigDir/LiveName.
func (d *Deployer) LivePath() string { return filepath.Join(d.ConfigDir, d.LiveName) }

// ReadLive reads the live file with live.Read (a *live.ReadError when it
// is missing, unreadable, too large or empty).
func (d *Deployer) ReadLive() ([]byte, error) { return live.Read(d.LivePath(), 0) }

// Untouched reports whether an Install of deployment id that started on a
// live file with the hex SHA-256 liveSHA256 has surely changed nothing: the
// live file still has that SHA-256 and no backup of id exists yet (the
// backup precedes the rename, and a restore leaves one too). It is false
// when either cannot be told, so a caller that must not guess treats it as
// "the live file may have changed".
func (d *Deployer) Untouched(id, liveSHA256 string) bool {
	if len(id) < 8 {
		return false
	}
	b, err := d.ReadLive()
	if err != nil {
		return false
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != liveSHA256 {
		return false
	}
	m, err := filepath.Glob(filepath.Join(d.ConfigDir, globEscape(d.LiveName)+".mooring-*-"+idTail(id)))
	return err == nil && len(m) == 0
}

// idTail is the last 8 characters of a UUIDv7: its random tail. The first
// 8 are a near-constant timestamp prefix, so two deployments in one second
// would share a backup name.
func idTail(id string) string {
	if len(id) <= 8 {
		return id
	}
	return id[len(id)-8:]
}

// globEscape quotes the glob metacharacters of s.
func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(s)
}

// Validate is the test step alone (step 3) for the rendering rendered:
// write a test file, run Helper.Test on it, delete it whatever the result.
// Nothing else in the config folder changes. A failed test is an *Error
// with Status DeploymentFailed (ErrTestFailed, ErrHelperUnavailable,
// ErrHelper or ErrFiles) and the masked problems in the Result; nil error
// means dhcpd -t accepted the file.
func (d *Deployer) Validate(ctx context.Context, rendered []byte) (Result, error) {
	r := &run{d: d, secrets: Secrets(rendered), uid: -1, gid: -1}
	res, err := r.test(ctx, rendered)
	if err != nil {
		return res, err
	}
	return Result{Status: store.DeploymentApplied}, nil
}

// Request is one Install.
type Request struct {
	// ID is the deployment's ID (a UUID); its last 8 hex characters (the random tail) name the
	// backup.
	ID string
	// LiveSHA256 is the hex SHA-256 of the live file the caller's drift
	// check accepted.
	LiveSHA256 string
	// Rendered is the file to install.
	Rendered []byte
}

// File operations, replaced by tests to inject failures.
var (
	osRename = os.Rename
	osRemove = os.Remove
	newFile  = writeNew
)

// tempPattern is the name of Install's temp file in the config folder.
var tempPattern = regexp.MustCompile(`^\.mooring-tmp-[0-9a-f]{16}$`)

// CleanLeftovers removes the test and temp files a crashed Install left in
// configDir: only regular files whose names match helperproto's
// TestNamePattern or the temp-file pattern exactly, never anything else.
// It logs one WARN per file removed (its name only) and returns how many
// it removed. A test file may hold the TSIG secret, so call it at startup.
func CleanLeftovers(configDir string, log *slog.Logger) (int, error) {
	es, err := os.ReadDir(configDir)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, e := range es {
		name := e.Name()
		if !e.Type().IsRegular() || (!helperproto.TestNamePattern.MatchString(name) && !tempPattern.MatchString(name)) {
			continue
		}
		if err := osRemove(filepath.Join(configDir, name)); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
		if log != nil {
			log.Warn("removed a leftover of an interrupted deployment", "file", name)
		}
	}
	return n, errors.Join(errs...)
}

// run is one Install: the deployment's ID, the old live file and the
// secrets to mask.
type run struct {
	d        *Deployer
	id       string
	old      []byte
	secrets  []string
	mode     os.FileMode
	uid, gid int
}

// Install puts req.Rendered in place of the live file, for the deployment
// req.ID (a UUID; its last 8 hex characters (the random tail) name the backup). It first
// requires the live file's SHA-256 to be req.LiveSHA256 (ErrDrift, nothing
// changed, otherwise), then follows architecture §9.1:
//
//  3. write .mooring-test-<16 hex>.conf (0600) in the config folder, run
//     Helper.Test on it and delete it whatever the result;
//  4. copy the live file to <LiveName>.mooring-<UTC stamp>-<id tail> next to
//     it (same owner, group and mode) and to DataDir/backups (0600);
//  5. write a temp file with the live file's mode, fsync it, rename it over
//     the live file and fsync the folder;
//  6. Helper.Restart, then Helper.WaitReady for RestartWait.
//
// A failure at 3 or 4 changes nothing: Status DeploymentFailed. A failure
// at 5 or 6 restores the old file the same way, restarts and waits again:
// DeploymentRestored when dhcpd comes up on it, DeploymentRestoreFailed
// when not. Every failure returns an *Error. Problems and errors are masked
// with helperproto.Mask and with every secret value of rendered and of the
// old live file, as literal text. Install ignores ctx's cancellation: once
// started it runs to an end, bounded by the helper's timeouts.
func (d *Deployer) Install(ctx context.Context, req Request) (Result, error) {
	ctx = context.WithoutCancel(ctx)
	id, rendered := req.ID, req.Rendered
	r := &run{d: d, id: id, secrets: Secrets(rendered), uid: -1, gid: -1}
	if len(id) < 8 {
		return r.fail(StepRead, ErrFiles, errors.New("deployment id too short"), "")
	}
	fi, err := os.Stat(d.LivePath())
	if err == nil {
		r.old, err = os.ReadFile(d.LivePath())
	}
	if err != nil {
		return r.fail(StepRead, ErrFiles, err, "")
	}
	r.secrets = append(r.secrets, Secrets(r.old)...)
	if sum := sha256.Sum256(r.old); hex.EncodeToString(sum[:]) != req.LiveSHA256 {
		return r.fail(StepRead, ErrDrift, errors.New("the live file is not the one the drift check accepted"), "")
	}
	r.mode = fi.Mode().Perm()
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		r.uid, r.gid = int(st.Uid), int(st.Gid)
	}
	d.Step(StepTest, StepStart)
	if res, err := r.test(ctx, rendered); err != nil {
		d.Step(StepTest, StepFailed)
		return res, err
	}
	d.Step(StepTest, StepOK)
	d.Step(StepBackup, StepStart)
	backup, err := r.backup()
	if err != nil {
		d.Step(StepBackup, StepFailed)
		return r.fail(StepBackup, ErrFiles, err, "")
	}
	d.Step(StepBackup, StepOK)
	merr := d.mark(MarkInstall, backup)
	d.Step(StepInstall, StepStart)
	if merr != nil {
		d.Step(StepInstall, StepFailed)
		return r.fail(StepInstall, ErrMark, merr, backup)
	}
	if renamed, err := r.replace(rendered); err != nil {
		d.Step(StepInstall, StepFailed)
		if !renamed {
			return r.fail(StepInstall, ErrFiles, err, backup)
		}
		return r.restore(ctx, StepInstall, ErrFiles, err, backup)
	}
	d.Step(StepInstall, StepOK)
	d.Step(StepRestart, StepStart)
	since, err := d.Helper.Restart(ctx)
	if err != nil {
		d.Step(StepRestart, StepFailed)
		return r.restore(ctx, StepRestart, helperKind(err), err, backup)
	}
	d.Step(StepRestart, StepOK)
	d.Step(StepWaitReady, StepStart)
	if err := d.Helper.WaitReady(ctx, since, d.wait()); err != nil {
		d.Step(StepWaitReady, StepFailed)
		return r.restore(ctx, StepWaitReady, helperKind(err), err, backup)
	}
	d.Step(StepWaitReady, StepOK)
	return Result{Status: store.DeploymentApplied, Backup: backup}, nil
}

// wait is RestartWait or its default.
func (d *Deployer) wait() time.Duration {
	if d.RestartWait > 0 {
		return d.RestartWait
	}
	return DefaultRestartWait
}

// mask masks s for output.
func (r *run) mask(s string) string { return Mask(s, r.secrets) }

// masked is err as a masked error of kind.
func (r *run) masked(kind, err error) error { return &stepError{kind: kind, msg: r.mask(err.Error())} }

// problems are the masked first lines of a helper output or of err.
func (r *run) problems(output string, err error) []string {
	var he *HelperError
	if output == "" && errors.As(err, &he) {
		output = he.Output
	}
	if output == "" && err != nil {
		output = err.Error()
	}
	var out []string
	for line := range strings.Lines(r.mask(output)) {
		if line = strings.TrimRight(line, " \t\r\n"); strings.TrimSpace(line) != "" && len(out) < maxProblems {
			out = append(out, line)
		}
	}
	return out
}

// fail ends a deployment that changed nothing.
func (r *run) fail(step string, kind, err error, backup string) (Result, error) {
	return r.failWith(step, kind, err, "", backup)
}

func (r *run) failWith(step string, kind, err error, output, backup string) (Result, error) {
	res := Result{Status: store.DeploymentFailed, Backup: backup, Problems: r.problems(output, err)}
	return res, &Error{Step: step, Status: res.Status, Err: r.masked(kind, err)}
}

// test is step 3.
func (r *run) test(ctx context.Context, rendered []byte) (Result, error) {
	var raw [8]byte
	rand.Read(raw[:])
	name := ".mooring-test-" + hex.EncodeToString(raw[:]) + ".conf"
	p := filepath.Join(r.d.ConfigDir, name)
	defer osRemove(p)
	if err := newFile(p, rendered, 0o600, -1, -1); err != nil {
		return r.fail(StepTest, ErrFiles, err, "")
	}
	resp, err := r.d.Helper.Test(ctx, name)
	var rm error
	if e := osRemove(p); e != nil {
		rm = fmt.Errorf("remove the test file %s: %w", name, e)
	}
	var res Result
	switch {
	case err != nil:
		res, err = r.fail(StepTest, helperKind(err), errors.Join(err, rm), "")
	case !resp.OK && resp.RC != helperproto.RCNotRun:
		res, err = r.failWith(StepTest, ErrTestFailed, errors.Join(fmt.Errorf("dhcpd -t refused the file (exit %d)", resp.RC), rm), resp.Output, "")
	case !resp.OK:
		res, err = r.failWith(StepTest, ErrHelper, errors.Join(errors.New("dhcpd -t did not run"), rm), resp.Output, "")
	case rm != nil:
		res, err = r.fail(StepTest, ErrFiles, rm, "")
	default:
		return Result{}, nil
	}
	if rm != nil && len(res.Problems) > 0 && !strings.Contains(strings.Join(res.Problems, "\n"), "remove the test file") {
		res.Problems = append(res.Problems, r.mask(rm.Error()))
	}
	return res, err
}

// backup is step 4; it returns the backup's name. A failure removes the
// copies it made.
func (r *run) backup() (string, error) {
	name := r.d.LiveName + ".mooring-" + time.Now().UTC().Format("20060102T150405Z") + "-" + idTail(r.id)
	p := filepath.Join(r.d.ConfigDir, name)
	if err := newFile(p, r.old, r.mode, r.uid, r.gid); err != nil {
		return "", err
	}
	if err := syncDir(r.d.ConfigDir); err != nil {
		osRemove(p)
		return "", err
	}
	dir := filepath.Join(r.d.DataDir, "backups")
	err := os.MkdirAll(dir, 0o700)
	if err == nil {
		err = newFile(filepath.Join(dir, name), r.old, 0o600, -1, -1)
	}
	if err == nil {
		err = syncDir(dir)
	}
	if err != nil {
		osRemove(p)
		return "", err
	}
	return name, nil
}

// tempPath is a fresh temp file name in the config folder.
func (r *run) tempPath() string {
	var raw [8]byte
	rand.Read(raw[:])
	return filepath.Join(r.d.ConfigDir, ".mooring-tmp-"+hex.EncodeToString(raw[:]))
}

// replace is step 5 for b: a temp file in the config folder with the live
// file's mode, owner and group, fsynced, renamed over the live file, and
// the folder fsynced. renamed reports whether the rename happened.
func (r *run) replace(b []byte) (renamed bool, err error) {
	tmp := r.tempPath()
	if err := newFile(tmp, b, r.mode, r.uid, r.gid); err != nil {
		return false, err
	}
	if err := osRename(tmp, r.d.LivePath()); err != nil {
		osRemove(tmp)
		return false, err
	}
	return true, syncDir(r.d.ConfigDir)
}

// restore is step 8: the failure at step is reported, the old file put
// back by a copy (replace: temp file, fsync, rename; a backup stays an
// immutable copy, never linked to the live file), dhcpd restarted and
// waited for.
func (r *run) restore(ctx context.Context, step string, kind, cause error, backup string) (Result, error) {
	res := Result{Status: store.DeploymentRestored, Backup: backup, Problems: r.problems("", cause)}
	e := &Error{Step: step, Status: res.Status, Err: r.masked(kind, cause)}
	var rerr error
	if err := r.d.mark(MarkRestore, backup); err != nil && r.d.Log != nil {
		r.d.Log.Warn("the put-back could not be marked; the old file is put back all the same",
			"deployment", r.id, "error_type", fmt.Sprintf("%T", err))
	}
	r.d.Step(StepRestore, StepStart)
	defer func() {
		if rerr != nil {
			r.d.Step(StepRestore, StepFailed)
		} else {
			r.d.Step(StepRestore, StepOK)
		}
	}()
	if _, err := r.replace(r.old); err != nil {
		e.RestoreStep, rerr = StepInstall, r.masked(ErrFiles, err)
	} else if since, err := r.d.Helper.Restart(ctx); err != nil {
		e.RestoreStep, rerr = StepRestart, r.masked(helperKind(err), err)
		res.Problems = append(res.Problems, prefixed(r.problems("", err))...)
	} else if err := r.d.Helper.WaitReady(ctx, since, r.d.wait()); err != nil {
		e.RestoreStep, rerr = StepWaitReady, r.masked(helperKind(err), err)
		res.Problems = append(res.Problems, prefixed(r.problems("", err))...)
	}
	if rerr != nil {
		res.Status, e.Status, e.RestoreErr = store.DeploymentRestoreFailed, store.DeploymentRestoreFailed, rerr
	}
	if r.d.Log != nil {
		msg := "deployment failed, previous file restored"
		if rerr != nil {
			msg = "deployment failed and its restore failed: dhcpd may be down or on an untested file"
		}
		r.d.Log.Warn(msg, "deployment", r.id, "status", string(res.Status), "error", e.Error())
	}
	return res, e
}

// prefixed marks restore problem lines.
func prefixed(lines []string) []string {
	for i := range lines {
		lines[i] = "restore: " + lines[i]
	}
	return lines
}

// helperKind classifies a Helper error: ErrHelperUnavailable when the
// socket could not be dialled, else ErrHelper.
func helperKind(err error) error {
	var oe *net.OpError
	if errors.As(err, &oe) && oe.Op == "dial" {
		return ErrHelperUnavailable
	}
	return ErrHelper
}

// writeNew creates p (it must not exist) with mode, and owner and group
// when uid is not -1, writes b and fsyncs it. A failure removes p.
func writeNew(p string, b []byte, mode os.FileMode, uid, gid int) (err error) {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(p)
		}
	}()
	if err := f.Chmod(mode); err != nil {
		return err
	}
	if uid != -1 {
		if err := f.Chown(uid, gid); err != nil {
			return err
		}
	}
	if _, err := f.Write(b); err != nil {
		return err
	}
	return f.Sync()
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

// redacted replaces a masked value.
const redacted = "[REDACTED]"

// Mask is helperproto.Mask of s with, in addition, every non-empty value
// in secrets replaced as a literal substring, so a secret dhcpd prints
// without its keyword (on a line of its own) is masked too.
func Mask(s string, secrets []string) string {
	vs := slices.Clone(secrets)
	slices.SortFunc(vs, func(a, b string) int { return len(b) - len(a) })
	for _, v := range vs {
		if v != "" {
			s = strings.ReplaceAll(s, v, redacted)
		}
	}
	return helperproto.Mask(s)
}

// secretFallback finds what follows a "secret", comments between skipped, up
// to the ';' or the end of the line, in text the lexer refuses or misreads.
var secretFallback = regexp.MustCompile(`(?i)\bsecret\b(?:[\s:=]|#[^\n]*\n)*"?([^;"{}\n]+)`)

// Secrets returns the value of every secret statement in conf (quotes
// removed), for Mask; a value in several parts gives each part. In a file
// with a string left open the lexer refuses the file or takes statements for
// a string's text, so there the words after any "secret" count too: rather
// too much masked than a key shown.
func Secrets(conf []byte) []string {
	var out []string
	toks, err := lexer.Lex(string(conf))
	misread := err != nil
	for i := 0; i < len(toks); i++ {
		if toks[i].Kind == lexer.String && strings.Contains(toks[i].Text, "\n") {
			misread = true
		}
		if toks[i].Kind != lexer.Word || !strings.EqualFold(toks[i].Text, "secret") {
			continue
		}
	value:
		for i+1 < len(toks) {
			switch t := toks[i+1]; {
			case t.Kind.IsTrivia():
			case t.Kind == lexer.String:
				if v := strings.TrimSuffix(strings.TrimPrefix(t.Text, `"`), `"`); v != "" {
					out = append(out, v)
				}
				misread = misread || strings.Contains(t.Text, "\n")
			case t.Kind == lexer.Word:
				out = append(out, t.Text)
			case t.Kind == lexer.Semi || t.Kind == lexer.LBrace || t.Kind == lexer.RBrace || t.Kind == lexer.EOF:
				break value
			}
			i++
		}
	}
	if misread {
		for _, m := range secretFallback.FindAllSubmatch(conf, -1) {
			for i, w := range strings.Fields(string(m[1])) {
				if i == 0 || len(w) >= 4 { // a short word would be masked all over the file
					out = append(out, w)
				}
			}
		}
	}
	return out
}

// MarkInterrupted marks every deployment left DeploymentRunning (the API
// stopped in the middle of it) as DeploymentInterrupted, finished now, and
// logs one WARN line each. It returns how many it marked. The live file
// may then hold either the deployment's revision or the one before it
// (GET /v1/live compares it with both), and the target may be stopped.
func MarkInterrupted(ctx context.Context, st store.Store, log *slog.Logger) (int, error) {
	list, err := st.DeploymentList(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range list {
		if d.Status != store.DeploymentRunning {
			continue
		}
		d.Status, d.Finished = store.DeploymentInterrupted, time.Now().UTC()
		if err := st.DeploymentUpdate(ctx, d); err != nil {
			return n, err
		}
		n++
		if log != nil {
			log.Warn("deployment interrupted: the API stopped during it; the live file may hold either revision and dhcpd may be stopped: check that the target container runs (docker inspect) and GET /v1/live",
				"deployment", d.ID, "revision", d.RevisionID, "started", d.Started)
		}
	}
	return n, nil
}

// Defaults of SocketHelper, matching mooring-helper's.
const (
	// DefaultHelperTimeout is MOORING_HELPER_TIMEOUT_S's default.
	DefaultHelperTimeout = 60 * time.Second
	// DefaultSettle is MOORING_READY_SETTLE_S's default.
	DefaultSettle = 2 * time.Second
	// DefaultStopTimeout is Docker's default stop timeout, used when
	// MOORING_TARGET_STOP_S is unset.
	DefaultStopTimeout = 10 * time.Second
	// callMargin is the slack for the exchange itself.
	callMargin = 5 * time.Second
)

// SocketHelper is the Helper reached over mooring-helper's Unix socket
// (helperproto.Call). Its durations mirror the helper's settings so every
// call's context outlives the helper's own work.
type SocketHelper struct {
	// Socket is the helper's socket (MOORING_HELPER_SOCKET).
	Socket string
	// HelperTimeout is the helper's MOORING_HELPER_TIMEOUT_S; 0 means
	// DefaultHelperTimeout.
	HelperTimeout time.Duration
	// Settle is the helper's MOORING_READY_SETTLE_S; 0 means
	// DefaultSettle.
	Settle time.Duration
	// StopTimeout is the helper's MOORING_TARGET_STOP_S; 0 means
	// DefaultStopTimeout.
	StopTimeout time.Duration
}

func orDefault(v, def time.Duration) time.Duration {
	if v > 0 {
		return v
	}
	return def
}

// restartTimeout bounds a restart call: the stop timeout plus the helper's
// whole budget (its timeout plus settle, which bounds the start), plus the
// margin.
func (h *SocketHelper) restartTimeout() time.Duration {
	return orDefault(h.StopTimeout, DefaultStopTimeout) + orDefault(h.HelperTimeout, DefaultHelperTimeout) +
		orDefault(h.Settle, DefaultSettle) + callMargin
}

// waitTimeout bounds a wait-ready call of timeout: the wait, the settle
// window after the marker, and the margin.
func (h *SocketHelper) waitTimeout(timeout time.Duration) time.Duration {
	return timeout + orDefault(h.Settle, DefaultSettle) + callMargin
}

// testTimeout bounds a test call.
func (h *SocketHelper) testTimeout() time.Duration {
	return orDefault(h.HelperTimeout, DefaultHelperTimeout) + orDefault(h.Settle, DefaultSettle) + callMargin
}

// WorstCase is the longest an Install can take with restartWait: one test,
// then a restart and a wait for the new file and again for its restore,
// each bounded as the calls are, plus the margin of the file work. An HTTP
// write deadline for a deployment is sized from it.
func (h *SocketHelper) WorstCase(restartWait time.Duration) time.Duration {
	if restartWait <= 0 {
		restartWait = DefaultRestartWait
	}
	secs := time.Duration(max(1, int((restartWait+time.Second-1)/time.Second))) * time.Second
	return h.testTimeout() + 2*(h.restartTimeout()+h.waitTimeout(secs)) + 3*callMargin
}

// Test sends a test request and returns the answer as is: OK, or dhcpd's
// exit code (RC not helperproto.RCNotRun) when dhcpd refused the file, or
// RCNotRun when nothing ran.
func (h *SocketHelper) Test(ctx context.Context, name string) (helperproto.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, h.testTimeout())
	defer cancel()
	return helperproto.Call(ctx, h.Socket, helperproto.Request{Op: helperproto.OpTest, Name: name})
}

// Restart sends a restart request and returns the helper's time; an
// answer that is not OK is a *HelperError.
func (h *SocketHelper) Restart(ctx context.Context) (time.Time, error) {
	ctx, cancel := context.WithTimeout(ctx, h.restartTimeout())
	defer cancel()
	resp, err := helperproto.Call(ctx, h.Socket, helperproto.Request{Op: helperproto.OpRestart})
	if err != nil {
		return time.Time{}, err
	}
	if !resp.OK {
		return time.Time{}, &HelperError{Op: helperproto.OpRestart, RC: resp.RC, Output: resp.Output}
	}
	t, err := time.Parse(time.RFC3339Nano, resp.Time)
	if err != nil {
		return time.Time{}, fmt.Errorf("helper restart: bad time: %w", err)
	}
	return t, nil
}

// WaitReady sends a wait-ready request for timeout (rounded up to whole
// seconds); an answer that is not OK is a *HelperError.
func (h *SocketHelper) WaitReady(ctx context.Context, since time.Time, timeout time.Duration) error {
	secs := max(1, int((timeout+time.Second-1)/time.Second))
	ctx, cancel := context.WithTimeout(ctx, h.waitTimeout(time.Duration(secs)*time.Second))
	defer cancel()
	resp, err := helperproto.Call(ctx, h.Socket, helperproto.Request{Op: helperproto.OpWaitReady,
		Since: since.UTC().Format(time.RFC3339Nano), TimeoutS: secs})
	if err != nil {
		return err
	}
	if !resp.OK {
		return &HelperError{Op: helperproto.OpWaitReady, RC: resp.RC, Output: resp.Output}
	}
	return nil
}

// DDNSLog sends a ddns-log request, bounded by the helper's scan cap; an
// answer that is not OK is a *HelperError.
func (h *SocketHelper) DDNSLog(ctx context.Context, since time.Time) (helperproto.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, helperproto.DDNSScanCap+callMargin)
	defer cancel()
	resp, err := helperproto.Call(ctx, h.Socket, helperproto.Request{Op: helperproto.OpDDNSLog,
		Since: since.UTC().Format(time.RFC3339Nano)})
	if err != nil {
		return helperproto.Response{}, err
	}
	if !resp.OK {
		return helperproto.Response{}, &HelperError{Op: helperproto.OpDDNSLog, RC: resp.RC, Output: resp.Output}
	}
	return resp, nil
}

// IsBusy reports whether err is the helper refusing a request because
// another runs (or it has too many connections).
func IsBusy(err error) bool {
	var he *HelperError
	return errors.As(err, &he) && strings.HasPrefix(he.Output, "refused: helper busy")
}
