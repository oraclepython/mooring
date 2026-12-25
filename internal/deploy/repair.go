package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/store"
)

// What brings a deployment that Mooring was stopped in the middle of to an
// end: a look at what is there, and two repairs.

// FileState says which file is live.
type FileState string

// The states of the live file.
const (
	FileOld        FileState = "old"
	FileNew        FileState = "new"
	FileOther      FileState = "other"
	FileUnreadable FileState = "unreadable"
)

// Look is what Deployer.Look found.
type Look struct {
	File FileState
	// Loaded: dhcpd runs, and it started after the live file was written.
	Loaded bool
	// Silent: the helper could not be reached, so Loaded is not known.
	Silent bool
	// Problems say why Loaded is false, masked; at most maxProblems lines.
	Problems []string
}

// maxLooks bounds how often Look asks about a file that keeps changing.
const maxLooks = 2

// Look compares the live file with the two hashes and asks the helper
// whether dhcpd runs on it, waiting at most wait (0 means RestartWait) for a
// start that is under way. It changes nothing.
func (d *Deployer) Look(ctx context.Context, oldSHA256, newSHA256 string, wait time.Duration) Look {
	if wait <= 0 {
		wait = d.wait()
	}
	state := func(b []byte) FileState {
		switch hashOf(b) {
		case newSHA256:
			return FileNew
		case oldSHA256:
			return FileOld
		}
		return FileOther
	}
	b, written, err := d.readStamped()
	if err != nil {
		return Look{File: FileUnreadable}
	}
	for range maxLooks {
		l := Look{File: state(b)}
		if l.File == FileOther {
			return l
		}
		// The modification time, not the change time: the target's
		// entrypoint changes the file's owner at each start.
		werr := d.Helper.WaitReady(ctx, written, wait)
		again, rewritten, err := d.readStamped()
		if err != nil {
			return Look{File: FileUnreadable}
		}
		if bytes.Equal(again, b) && rewritten.Equal(written) {
			if werr == nil {
				l.Loaded = true
				return l
			}
			l.Silent = helperKind(werr) == ErrHelperUnavailable
			l.Problems = (&run{secrets: Secrets(b)}).problems("", werr)
			return l
		}
		b, written = again, rewritten
	}
	return Look{File: FileOther}
}

// Finish restarts dhcpd on the live file, whose SHA-256 must be sha256Hex
// (else ErrDrift, nothing done), and waits for it. It never changes the file.
// It ignores ctx's cancellation, as Install does.
func (d *Deployer) Finish(ctx context.Context, sha256Hex string) (problems []string, err error) {
	ctx = context.WithoutCancel(ctx)
	r := &run{d: d}
	b, _, err := d.readStamped()
	if err != nil {
		return r.repairFailed(StepRead, ErrFiles, err)
	}
	r.secrets = Secrets(b)
	if hashOf(b) != sha256Hex {
		return r.repairFailed(StepRead, ErrDrift, errors.New("the live file is not the one to finish"))
	}
	return r.restartAndWait(ctx)
}

// PutBack puts dep's backup, whose SHA-256 must be oldSHA256, in place of the
// live file, whatever that is now or if it is missing, restarts dhcpd and
// waits for it. It ignores ctx's cancellation, as Install does.
func (d *Deployer) PutBack(ctx context.Context, dep store.Deployment, oldSHA256 string) (problems []string, err error) {
	ctx = context.WithoutCancel(ctx)
	r := &run{d: d, id: dep.ID}
	if b, _, err := d.readStamped(); err == nil {
		r.secrets = Secrets(b)
	}
	old, err := d.original(dep, oldSHA256)
	if errors.Is(err, ErrNoBackup) {
		return r.repairFailed(StepRead, ErrNoBackup, err)
	}
	if err != nil {
		return r.repairFailed(StepRead, ErrFiles, err)
	}
	r.secrets = append(r.secrets, Secrets(old)...)
	if r.mode, r.uid, r.gid, err = d.putBackOwner(dep.Backup); err != nil {
		return r.repairFailed(StepRead, ErrFiles, err)
	}
	if err := d.mark(MarkRestore, dep.Backup); err != nil {
		return r.repairFailed(StepRestore, ErrMark, err)
	}
	d.Step(StepRestore, StepStart)
	if _, err := r.replace(old); err != nil {
		d.Step(StepRestore, StepFailed)
		return r.repairFailed(StepRestore, ErrFiles, err)
	}
	d.Step(StepRestore, StepOK)
	return r.restartAndWait(ctx)
}

// original is the first copy of dep's backup whose SHA-256 is sha256Hex:
// ErrNoBackup when there is no copy at all.
func (d *Deployer) original(dep store.Deployment, sha256Hex string) ([]byte, error) {
	if err := d.checkBackupName(dep); err != nil {
		return nil, err
	}
	found := false
	for b, err := range d.backupCopies(dep.Backup) {
		if err == nil && hashOf(b) == sha256Hex {
			return b, nil
		}
		found = true
	}
	if !found {
		return nil, ErrNoBackup
	}
	return nil, errors.New("the backup is not the file it was")
}

// putBackOwner is the mode, owner and group PutBack gives the live file:
// those it has; when it is missing, those of the backup in the config folder;
// when that is missing too, 0640 and the config folder's owner and group.
func (d *Deployer) putBackOwner(backup string) (mode os.FileMode, uid, gid int, err error) {
	fi, err := os.Stat(d.LivePath())
	if errors.Is(err, fs.ErrNotExist) {
		fi, err = os.Lstat(filepath.Join(d.ConfigDir, backup))
		if errors.Is(err, fs.ErrNotExist) || (err == nil && !fi.Mode().IsRegular()) {
			if fi, err = os.Stat(d.ConfigDir); err == nil {
				uid, gid = owner(fi)
				return 0o640, uid, gid, nil
			}
		}
	}
	if err != nil {
		return 0, -1, -1, err
	}
	uid, gid = owner(fi)
	return fi.Mode().Perm(), uid, gid, nil
}

// restartAndWait ends a repair: it restarts dhcpd and waits for it.
func (r *run) restartAndWait(ctx context.Context) ([]string, error) {
	r.d.Step(StepRestart, StepStart)
	since, err := r.d.Helper.Restart(ctx)
	if err != nil {
		r.d.Step(StepRestart, StepFailed)
		return r.repairFailed(StepRestart, helperKind(err), err)
	}
	r.d.Step(StepRestart, StepOK)
	r.d.Step(StepWaitReady, StepStart)
	if err := r.d.Helper.WaitReady(ctx, since, r.d.wait()); err != nil {
		r.d.Step(StepWaitReady, StepFailed)
		return r.repairFailed(StepWaitReady, helperKind(err), err)
	}
	r.d.Step(StepWaitReady, StepOK)
	return nil, nil
}

// repairFailed ends a repair that did not finish: the deployment stays
// interrupted.
func (r *run) repairFailed(step string, kind, err error) ([]string, error) {
	return r.problems("", err), &Error{Step: step, Status: store.DeploymentInterrupted, Err: r.masked(kind, err)}
}

// readStamped reads the live file and its modification time from one open
// file. It refuses what is not a regular file, is empty or is above
// live.DefaultMax.
func (d *Deployer) readStamped() ([]byte, time.Time, error) {
	// O_NONBLOCK: a pipe in the file's place must not hold the caller.
	f, err := os.OpenFile(d.LivePath(), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, time.Time{}, err
	}
	if !fi.Mode().IsRegular() {
		return nil, time.Time{}, errNotRegular
	}
	b, err := io.ReadAll(io.LimitReader(f, live.DefaultMax+1))
	if err != nil {
		return nil, time.Time{}, err
	}
	if int64(len(b)) > live.DefaultMax {
		return nil, time.Time{}, errors.New("the live file is too large")
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, time.Time{}, errors.New("the live file is empty")
	}
	return b, fi.ModTime(), nil
}

// owner is fi's owner and group, or -1 where they cannot be told.
func owner(fi fs.FileInfo) (uid, gid int) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), int(st.Gid)
	}
	return -1, -1
}

// hashOf is b's SHA-256 in hex.
func hashOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
