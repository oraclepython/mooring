package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/live"
	"github.com/oraclepython/mooring/internal/preserve"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// A preserved copy holds the TSIG secret: no answer, log line or error here
// carries the content of a file.

const (
	// preserveDeadline is the write deadline of POST /v1/preserved.
	preserveDeadline = 2 * time.Minute
	maxNoteRunes     = 200
	preservedBusy    = "a deployment, restore, restart or another preserved copy is running; try again when it has ended"
)

// RegisterPreserved registers the routes of the preserved copies (none is
// batchable), removes what an interrupted copy or removal left and records the
// copies on disk that have no record; call it before serving, after
// RegisterDeployments.
func (s *Server) RegisterPreserved() {
	if s.cfg.DataDir != "" {
		if err := preserve.Clean(s.preservedDir()); err != nil {
			s.log.Error("preserved copies not cleaned", "err_type", errType(err), "err", err)
		}
		s.adoptPreserved(context.Background())
	}
	s.HandleFunc("GET /v1/preserved", s.handlePreservedList)
	s.HandleFunc("GET /v1/preserved/{id}", s.handlePreserved)
	s.HandleFunc("POST /v1/preserved", s.handlePreserve)
	s.HandleFunc("DELETE /v1/preserved/{id}", s.handlePreservedDelete)
	s.HandleFunc("POST /v1/preserved/{id}/restore", s.handlePreservedRestore)
}

func (s *Server) preservedDir() string { return filepath.Join(s.cfg.DataDir, "preserved") }

// adoptPreserved records every copy on disk that has no record: the database
// was put back from before the copy (a copy's own mooring.db never lists it),
// or a crash came between the copy and the record. No folder is removed.
func (s *Server) adoptPreserved(ctx context.Context) {
	ids, err := preserve.List(s.preservedDir())
	if err != nil {
		s.log.Warn("preserved copies on disk not listed", "err_type", errType(err), "err", err)
		return
	}
	for _, id := range ids {
		added, err := s.adoptCopy(ctx, id)
		switch {
		case err != nil:
			s.log.Warn("preserved copy on disk not read", "preserved", id, "err_type", errType(err), "err", err)
		case added:
			s.log.Info("preserved copy found on disk, record added", "preserved", id)
		}
	}
}

// adoptCopy adds the record of the copy id from its manifest, unless there is
// one already.
func (s *Server) adoptCopy(ctx context.Context, id string) (bool, error) {
	if _, err := s.store.PreservedGet(ctx, id); !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	m, err := preserve.Read(s.preservedDir(), id)
	if err != nil {
		return false, err
	}
	err = s.store.PreservedAdd(ctx, store.Preserved{ID: id, Note: m.Note, RevisionID: m.RevisionID, DeploymentID: m.DeploymentID,
		RenderedSHA256: m.RenderedSHA256, ManifestSHA256: m.SHA256, Created: m.Created, Size: m.Size()})
	return err == nil, err
}

// preservedView is a preserved copy as shown.
type preservedView struct {
	ID             string    `json:"id"`
	Created        time.Time `json:"created"`
	Note           string    `json:"note"`
	RevisionID     string    `json:"revision_id"`
	DeploymentID   string    `json:"deployment_id,omitempty"`
	RenderedSHA256 string    `json:"rendered_sha256"`
	Size           int64     `json:"size"`
	LeasesAbsent   bool      `json:"leases_absent"`
	// Intact is whether the folder holds what its manifest lists, now.
	Intact bool   `json:"intact"`
	Damage string `json:"damage,omitempty"`
	// Current is whether the copy is of the deployed state.
	Current bool `json:"current"`
}

func (s *Server) viewOfPreserved(p store.Preserved, baseSHA string) preservedView {
	v := preservedView{ID: p.ID, Created: p.Created, Note: p.Note, RevisionID: p.RevisionID, DeploymentID: p.DeploymentID,
		RenderedSHA256: p.RenderedSHA256, Size: p.Size, Intact: true, Current: p.RenderedSHA256 == baseSHA}
	if err := preserve.Verify(s.preservedDir(), p.ID, p.ManifestSHA256); err != nil {
		v.Intact, v.Damage = false, strings.TrimPrefix(err.Error(), "preserve: ")
	}
	// False when the manifest cannot be read.
	m, err := preserve.Read(s.preservedDir(), p.ID)
	v.LeasesAbsent = err == nil && m.LeasesAbsent
	return v
}

// deployedSHA is the rendered hash of the draft's base; "" before an import.
func (s *Server) deployedSHA(ctx context.Context) (string, error) {
	dr, err := s.store.Draft(ctx)
	if errors.Is(err, store.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	rev, err := s.store.Revision(ctx, dr.BaseID)
	return rev.RenderedSHA256, err
}

func noSuchPreserved() deployProblem {
	return newDeployProblem(http.StatusNotFound, "not_found", "no such preserved copy")
}

// failPreserved answers a failure to read or delete a preserved record.
func (s *Server) failPreserved(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.writeDeployProblem(w, r, noSuchPreserved())
		return
	}
	s.fail(w, r, err)
}

// preserveFailed logs why a copy could not be written or removed and is the
// answer, which does not say.
func (s *Server) preserveFailed(msg string, err error) error {
	s.log.Error("preserved copy failed", "err_type", errType(err), "err", err)
	p := newDeployProblem(http.StatusInternalServerError, "preserve_failed", msg)
	return &p
}

// Error lets a refusal decided under Exclusive travel as an error.
func (p *deployProblem) Error() string { return p.Errors[0].Code }

// exclusive runs f as the only change to the deployed state, the preserved
// copies included, and answers its error; it reports whether f ran and
// succeeded. Nothing is written to w while the hold lasts.
func (s *Server) exclusive(w http.ResponseWriter, r *http.Request, f func() error) bool {
	var err error
	if !s.pipeline.Exclusive(func() { err = f() }) {
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusConflict, "deployment_running", preservedBusy))
		return false
	}
	var p *deployProblem
	switch {
	case err == nil:
		return true
	case errors.As(err, &p):
		s.writeDeployProblem(w, r, *p)
	default:
		s.failPreserved(w, r, err)
	}
	return false
}

// handlePreservedList is GET /v1/preserved, newest first.
func (s *Server) handlePreservedList(w http.ResponseWriter, r *http.Request) {
	pg, ok := s.parsePageOrFail(w, r)
	if !ok {
		return
	}
	list, total, err := s.store.PreservedPage(r.Context(), pg.limit, pg.offset)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	sha, err := s.deployedSHA(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	out := make([]preservedView, len(list))
	for i, p := range list {
		out[i] = s.viewOfPreserved(p, sha)
	}
	writeJSON(w, http.StatusOK, map[string]any{"preserved": out, "page": pageObject(total, pg)})
}

// handlePreserved is GET /v1/preserved/{id}.
func (s *Server) handlePreserved(w http.ResponseWriter, r *http.Request) {
	p, err := s.store.PreservedGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failPreserved(w, r, err)
		return
	}
	sha, err := s.deployedSHA(r.Context())
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s.viewOfPreserved(p, sha))
}

// noteOfBody is the note of a POST /v1/preserved body, every run of white
// space one space, so it can be typed again to confirm a delete.
func noteOfBody(raw []byte) (string, error) {
	var in struct {
		Note string `json:"note"`
	}
	if err := decodeStrict(raw, &in); err != nil {
		return "", err
	}
	note := strings.Join(strings.Fields(in.Note), " ")
	// Control characters are looked for in the note as sent: Fields drops some.
	if n := utf8.RuneCountInString(note); n < 1 || n > maxNoteRunes || strings.ContainsFunc(in.Note, unicode.IsControl) {
		return "", validate.Errors{{Path: "note", Code: "invalid_value", Message: "a note of 1 to 200 characters without control characters is required"}}
	}
	return note, nil
}

// handlePreserve is POST /v1/preserved: a copy of the deployed state.
func (s *Server) handlePreserve(w http.ResponseWriter, r *http.Request) {
	raw, err := readBody(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	note, err := noteOfBody(raw)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(preserveDeadline)); err != nil {
		s.log.Debug("write deadline not extended", "err_type", errType(err))
	}
	var p store.Preserved
	if !s.exclusive(w, r, func() (err error) {
		p, err = s.preserveDeployed(r.Context(), note)
		return err
	}) {
		return
	}
	w.Header().Set("Location", "/v1/preserved/"+p.ID)
	// The copy is of the base, so it is current.
	writeJSON(w, http.StatusCreated, s.viewOfPreserved(p, p.RenderedSHA256))
}

// preserveDeployed writes a copy of the draft's base, which the live file
// must be, and records it. It must run under Exclusive.
func (s *Server) preserveDeployed(ctx context.Context, note string) (store.Preserved, error) {
	var none store.Preserved
	dr, err := s.store.Draft(ctx)
	if errors.Is(err, store.ErrNotFound) {
		p := newDeployProblem(http.StatusConflict, "not_imported", "nothing is imported yet; run POST /v1/import/live")
		return none, &p
	}
	if err != nil {
		return none, err
	}
	conf, err := s.readLive()
	if err != nil {
		return none, err
	}
	rev, err := s.store.Revision(ctx, dr.BaseID)
	if err != nil {
		return none, err
	}
	base, _, err := s.pipeline.Revision(ctx, dr.BaseID)
	if err != nil {
		return none, err
	}
	// The parse error is not shown: an unparseable file is drift.
	if same, err := live.SemanticallyEqual(base, conf); err != nil || !same {
		p := newDeployProblem(http.StatusConflict, draft.CodeDrift,
			"the live file "+s.cfg.LiveFile+" is not the last deployed revision; nothing was kept")
		return none, &p
	}
	id, err := uuid.NewV7()
	if err != nil {
		return none, err
	}
	p := store.Preserved{ID: id.String(), Note: note, RevisionID: rev.ID, RenderedSHA256: rev.RenderedSHA256, Created: s.clock().UTC()}
	in := preserve.Input{ID: p.ID, Created: p.Created, Note: note, RevisionID: rev.ID, RenderedSHA256: rev.RenderedSHA256,
		Conf: conf, Model: rev.Model,
		LeasesPath: filepath.Join(filepath.Dir(s.cfg.LiveFile), "dhcpd.leases"), Snapshot: s.store.SnapshotTo}
	deployments, err := s.store.DeploymentList(ctx) // newest first
	if err != nil {
		return none, err
	}
	for _, d := range deployments {
		if d.Status == store.DeploymentApplied && d.RenderedSHA256 == rev.RenderedSHA256 {
			if in.Deployment, err = json.Marshal(viewOfDeployment(d)); err != nil {
				return none, err
			}
			p.DeploymentID, in.DeploymentID = d.ID, d.ID
			break
		}
	}
	m, err := preserve.Create(ctx, s.preservedDir(), in)
	if err != nil {
		return none, s.preserveFailed("the copy could not be made; nothing was kept", err)
	}
	p.Size, p.ManifestSHA256 = m.Size(), m.SHA256
	if err := s.store.PreservedAdd(ctx, p); err != nil {
		if rerr := preserve.Remove(s.preservedDir(), p.ID); rerr != nil {
			s.log.Error("preserved copy without a record not removed", "preserved", p.ID, "err_type", errType(rerr), "err", rerr)
		}
		return none, err
	}
	return p, nil
}

// handlePreservedDelete is DELETE /v1/preserved/{id}: the folder first, so a
// failure keeps the record.
func (s *Server) handlePreservedDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if !s.exclusive(w, r, func() error {
		p, err := s.store.PreservedGet(ctx, r.PathValue("id"))
		if err != nil {
			return err
		}
		if err := preserve.Remove(s.preservedDir(), p.ID); err != nil {
			return s.preserveFailed("the copy could not be removed; its record was kept", err)
		}
		return s.store.PreservedDelete(ctx, p.ID)
	}) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handlePreservedRestore is POST /v1/preserved/{id}/restore (If-Match: the
// draft head). It needs only the record, so a damaged copy restores too.
func (s *Server) handlePreservedRestore(w http.ResponseWriter, r *http.Request) {
	tag, err := ifMatch(r)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d, err := s.deployer()
	if err != nil {
		s.failDeployer(w, r, err)
		return
	}
	p, err := s.store.PreservedGet(r.Context(), r.PathValue("id"))
	if err != nil {
		s.failPreserved(w, r, err)
		return
	}
	// A copy found on disk may be of a revision this database never had.
	if _, err := s.store.Revision(r.Context(), p.RevisionID); errors.Is(err, store.ErrNotFound) {
		s.writeDeployProblem(w, r, newDeployProblem(http.StatusConflict, "not_restorable",
			"this copy's revision is not in Mooring's database; use step C of its RESTORE.txt"))
		return
	} else if err != nil {
		s.failStore(w, r, err)
		return
	}
	what := "preserved copy " + p.ID + " (" + p.Note + ")"
	if prefersAsync(r) {
		s.startAsyncDeploy(w, r, d, func(ctx context.Context) (*draft.Run, error) {
			return s.pipeline.BeginRestoreRevision(ctx, tag, p.RevisionID, what, d)
		}, s.restoreTail)
		return
	}
	defer s.publishDhcpd()
	s.extendDeadline(w)
	row, err := s.pipeline.RestoreRevision(r.Context(), tag, p.RevisionID, what, d)
	s.restoreTail(w, r, row, err)
}
