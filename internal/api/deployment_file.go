package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/deploy"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// The file of a deployment and its differences. Both routes only read, need
// no helper and answer masked text; the raw texts, which hold the secrets,
// never reach an error or the log.

// fileRefusal is a refusal of one of the two routes.
func fileRefusal(status int, code, message string) error {
	return &draft.Refusal{Status: status, Errors: validate.Errors{{Code: code, Message: message}}}
}

// fileDeployment is the deployment of the request's {id} and the Deployer
// that reads its backups (paths only: no helper), or writes the refusal.
func (s *Server) fileDeployment(w http.ResponseWriter, r *http.Request) (store.Deployment, *deploy.Deployer, bool) {
	if s.cfg.LiveFile == "" {
		_, err := ReadLiveFile(s.cfg) // the 404 no_live_file refusal
		s.fail(w, r, err)
		return store.Deployment{}, nil, false
	}
	x, err := s.store.DeploymentGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failStore(w, r, err)
		return store.Deployment{}, nil, false
	}
	return x, &deploy.Deployer{ConfigDir: filepath.Dir(s.cfg.LiveFile), LiveName: filepath.Base(s.cfg.LiveFile),
		DataDir: s.cfg.DataDir, Log: s.log}, true
}

// renderRevision renders the revision id, self-checked.
func (s *Server) renderRevision(ctx context.Context, id string) ([]byte, error) {
	rev, err := s.store.Revision(ctx, id)
	if err != nil {
		return nil, err
	}
	m := new(model.Model)
	if err := m.UnmarshalJSON(rev.Model); err != nil {
		return nil, err
	}
	return render.SelfCheck(m)
}

// neighbours returns every deployment newest first and the place of id.
func (s *Server) neighbours(ctx context.Context, id string) ([]store.Deployment, int, error) {
	list, _, err := s.store.DeploymentPage(ctx, "", 0, 0)
	if err != nil {
		return nil, 0, err
	}
	i := slices.IndexFunc(list, func(d store.Deployment) bool { return d.ID == id })
	if i < 0 {
		return nil, 0, store.ErrNotFound
	}
	return list, i, nil
}

// installedFile is the file x installed, raw. exact: its checksum is the one
// x recorded, taken from the revision's rendering, else the backup of the
// nearest newer deployment that has one, else the live file. When none is,
// it is the rendering as it is now, exact false.
func (s *Server) installedFile(ctx context.Context, dp *deploy.Deployer, x store.Deployment) (raw []byte, exact bool, err error) {
	is := func(b []byte) bool {
		h := sha256.Sum256(b)
		return hex.EncodeToString(h[:]) == x.RenderedSHA256
	}
	rendered, renderErr := s.renderRevision(ctx, x.RevisionID)
	if renderErr == nil && is(rendered) {
		return rendered, true, nil
	}
	list, i, err := s.neighbours(ctx, x.ID)
	if err != nil {
		return nil, false, err
	}
	for i--; i >= 0; i-- {
		if list[i].Backup == "" {
			continue
		}
		if b, err := dp.ReadBackup(list[i]); err == nil && is(b) {
			return b, true, nil
		}
		break
	}
	if b, err := ReadLiveFile(s.cfg); err == nil && is(b) {
		return b, true, nil
	}
	if renderErr != nil {
		return nil, false, fileRefusal(http.StatusConflict, "file_unavailable",
			"The file of this deployment cannot be shown: its configuration cannot be written again and no backup holds it.")
	}
	return rendered, false, nil
}

// handleDeploymentFile is GET /v1/deployments/{id}/file.
func (s *Server) handleDeploymentFile(w http.ResponseWriter, r *http.Request) {
	x, dp, ok := s.fileDeployment(w, r)
	if !ok {
		return
	}
	raw, exact, err := s.installedFile(r.Context(), dp, x)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	secrets := slices.Concat(deploy.Secrets(raw), s.knownSecrets(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{"text": deploy.Mask(string(raw), secrets), "exact": exact})
}

// diffLine is a draft.Line as shown.
type diffLine struct {
	Op   string `json:"op"`
	Old  int    `json:"old,omitzero"`
	New  int    `json:"new,omitzero"`
	Text string `json:"text"`
}

// diffView is the body of GET /v1/deployments/{id}/diff.
type diffView struct {
	Against       string     `json:"against"`
	Lines         []diffLine `json:"lines"`
	Added         int        `json:"added"`
	Removed       int        `json:"removed"`
	SecretChanged bool       `json:"secret_changed"`
	Exact         bool       `json:"exact"`
}

// handleDeploymentDiff is GET /v1/deployments/{id}/diff: from the file
// before the deployment, or from the live file, to the installed one.
func (s *Server) handleDeploymentDiff(w http.ResponseWriter, r *http.Request) {
	x, dp, ok := s.fileDeployment(w, r)
	if !ok {
		return
	}
	against := "before"
	if q := r.URL.Query(); q.Has("against") {
		against = q.Get("against")
	}
	var from []byte
	var err error
	switch against {
	case "before":
		from, err = dp.ReadBackup(x)
		if err != nil {
			err = s.noBackup(x, err)
		}
	case "live":
		from, err = ReadLiveFile(s.cfg)
		if rf, ok := errors.AsType[*draft.Refusal](err); ok && rf.Status == http.StatusServiceUnavailable {
			// the same refusal without the file's path
			err = fileRefusal(rf.Status, rf.Errors[0].Code, strings.Replace(rf.Errors[0].Message, s.cfg.LiveFile+" ", "", 1))
		}
	default:
		err = fileRefusal(http.StatusBadRequest, "invalid_against", "against must be before or live")
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	to, exact, err := s.installedFile(r.Context(), dp, x)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	v := diffOfFiles(from, to, s.knownSecrets(r.Context()))
	v.Against, v.Exact = against, exact
	writeJSON(w, http.StatusOK, v)
}

// noBackup is the refusal for x, whose backup ReadBackup answered err for.
func (s *Server) noBackup(x store.Deployment, err error) error {
	message := "There is no backup of the file before this deployment, so there is nothing to compare."
	switch {
	case !errors.Is(err, deploy.ErrNoBackup):
		s.log.Warn("backup not read", "deployment", x.ID, "err", err)
		message = "The backup of the file before this deployment cannot be read."
	case x.RecordOnly:
		message = "This deployment changed no file: it only recorded the configuration."
	}
	return fileRefusal(http.StatusConflict, "no_backup", message)
}

// diffOfFiles is the masked difference of two raw files. Both are masked
// with the secrets of both, and known, before they are compared.
func diffOfFiles(from, to []byte, known []string) diffView {
	secretsFrom, secretsTo := deploy.Secrets(from), deploy.Secrets(to)
	secrets := slices.Concat(secretsFrom, secretsTo, known)
	a, b := deploy.Mask(string(from), secrets), deploy.Mask(string(to), secrets)
	lines := draft.LineDiff(a, b)
	v := diffView{Lines: make([]diffLine, len(lines))}
	for i, l := range lines {
		v.Lines[i] = diffLine{Op: string(l.Op), Old: l.Old, New: l.New, Text: l.Text}
		switch l.Op {
		case '+':
			v.Added++
		case '-':
			v.Removed++
		}
	}
	// Other secrets alone may only mean that a key came or went. Where masking
	// kept every line in its place, a kept line shows whether what was masked
	// in it differs too.
	v.SecretChanged = !slices.Equal(secretsFrom, secretsTo)
	if v.SecretChanged && sameLineCount(string(from), a) && sameLineCount(string(to), b) {
		rawA, rawB := strings.Split(string(from), "\n"), strings.Split(string(to), "\n")
		v.SecretChanged = slices.ContainsFunc(lines, func(l draft.Line) bool {
			return l.Op == ' ' && rawA[l.Old-1] != rawB[l.New-1]
		})
	}
	return v
}

func sameLineCount(a, b string) bool { return strings.Count(a, "\n") == strings.Count(b, "\n") }
