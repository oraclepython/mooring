package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/conf/pos"
	"github.com/oraclepython/mooring/internal/conf/render"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
	"github.com/oraclepython/mooring/internal/validate"
)

// ReadLiveFile reads the live file named by cfg.LiveFile, at most MaxBody
// bytes. It returns a *draft.Refusal: 404 no_live_file when no path is
// configured, 503 live_unreadable when it cannot be read. The message names
// the path, never the file's content.
func ReadLiveFile(cfg Config) ([]byte, error) {
	if cfg.LiveFile == "" {
		return nil, &draft.Refusal{Status: http.StatusNotFound, Errors: validate.Errors{{Code: "no_live_file",
			Message: "no live file is configured (MOORING_CONFIG)"}}}
	}
	max := cfg.MaxBody
	if max <= 0 {
		max = DefaultMaxBody
	}
	unreadable := func(why string) error {
		return &draft.Refusal{Status: http.StatusServiceUnavailable, Errors: validate.Errors{{Code: "live_unreadable",
			Message: "the live file " + cfg.LiveFile + " " + why}}}
	}
	f, err := os.Open(cfg.LiveFile)
	if err != nil {
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil, unreadable("does not exist")
		case errors.Is(err, os.ErrPermission):
			return nil, unreadable("is not readable (permission denied)")
		}
		return nil, unreadable("cannot be opened")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, unreadable("cannot be read")
	}
	if int64(len(b)) > max {
		return nil, unreadable("is larger than the request body limit")
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return nil, unreadable("is empty")
	}
	return b, nil
}

// readLive reads the configured live file; see ReadLiveFile.
func (s *Server) readLive() ([]byte, error) { return ReadLiveFile(s.cfg) }

// handleImportLive is POST /v1/import/live: the first import, read from the
// live file instead of the request body. It answers as POST /v1/import.
func (s *Server) handleImportLive(w http.ResponseWriter, r *http.Request) {
	b, err := s.readLive()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if _, _, err := model.FromFile(string(b)); err != nil {
		writeProblem(w, http.StatusUnprocessableEntity, "import refused", validate.Errors{{Code: "live_unparseable",
			Message: "the live file " + s.cfg.LiveFile + " does not import: " + parseErrorText(err)}}, nil)
		return
	}
	s.importText(w, r, string(b))
}

// parseErrorText describes why the importer refused a file: the check ID and
// key path of a semantic refusal, or the line, column and fixed message of
// a syntax error. Never the text of any line.
func parseErrorText(err error) string {
	var se *model.SemanticError
	var pe *pos.Error
	switch {
	case errors.As(err, &se):
		return se.Error()
	case errors.As(err, &pe):
		return pe.Error()
	}
	return "unparseable"
}

// liveCompare is the live file compared with one revision: equal, and the
// secret-masked semantic diff (revision to live).
type liveCompare struct {
	Equal        bool                `json:"equal"`
	SemanticDiff []map[string]string `json:"semantic_diff"`
}

// liveView is the body of GET /v1/live.
type liveView struct {
	SHA256        string       `json:"sha256"`
	Size          int          `json:"size"`
	Parses        bool         `json:"parses"`
	ParseError    string       `json:"parse_error,omitempty"`
	Base          *liveCompare `json:"base"`
	Head          *liveCompare `json:"head"`
	RenderedEqual *bool        `json:"rendered_equal"`
}

// handleLive is GET /v1/live: the live file's SHA-256 and size, compared
// with the draft's base and head, and whether it equals the rendered head
// byte for byte.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	b, err := s.readLive()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	v := liveView{Size: len(b)}
	sum := sha256.Sum256(b)
	v.SHA256 = hex.EncodeToString(sum[:])
	live, _, err := model.FromFile(string(b))
	if err != nil {
		v.ParseError = parseErrorText(err)
		writeJSON(w, http.StatusOK, v)
		return
	}
	v.Parses = true
	d, err := s.store.Draft(r.Context())
	if errors.Is(err, store.ErrNotFound) {
		writeProblem(w, http.StatusConflict, "", validate.Errors{{Code: "not_imported",
			Message: "nothing is imported yet; run POST /v1/import/live"}}, nil)
		return
	}
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	base, _, err := s.pipeline.Revision(r.Context(), d.BaseID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	head, _, err := s.pipeline.Revision(r.Context(), d.HeadID)
	if err != nil {
		s.failStore(w, r, err)
		return
	}
	cmp := func(m *model.Model) (*liveCompare, error) {
		sem, err := maskedSemanticDiff(m, live)
		return &liveCompare{Equal: len(sem) == 0, SemanticDiff: sem}, err
	}
	if v.Base, err = cmp(base); err != nil {
		s.fail(w, r, err)
		return
	}
	if v.Head, err = cmp(head); err != nil {
		s.fail(w, r, err)
		return
	}
	out, err := renderBytes(head)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	eq := string(out) == string(b)
	v.RenderedEqual = &eq
	writeJSON(w, http.StatusOK, v)
}

// renderBytes renders m as the bytes dhcpd would read.
func renderBytes(m *model.Model) ([]byte, error) { return render.Render(m) }
