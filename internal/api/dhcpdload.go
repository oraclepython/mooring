package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/helperproto"
	"github.com/oraclepython/mooring/internal/store"
)

// dhcpdLoadView is the dhcpd block of GET /v1/drift: whether dhcpd has
// loaded the live file. State is loaded (the gate is open), stale (the file
// changed after dhcpd's own dhcpd-started event and its content is not known
// to be what dhcpd loaded), not_running or unknown.
// Times are RFC3339Nano UTC, "" if unknown.
type dhcpdLoadView struct {
	State         string         `json:"state"`
	StartedAt     string         `json:"started_at"`
	FileChangedAt string         `json:"file_changed_at"`
	LoadedAt      string         `json:"loaded_at"`
	Gate          dhcpdGateBlock `json:"gate"`
}

type dhcpdGateBlock struct {
	Open   bool   `json:"open"`
	Reason string `json:"reason"`
	Since  string `json:"since"`
}

// dhcpdLoad builds the block. loaded is the time of dhcpd's latest
// dhcpd-started event since the container started (zero: none). Stale needs
// that event: without it the file's change time is compared to nothing (the
// entrypoint's chown bumps it just after the container starts), so there is
// no false stale. loadedSHA is the sha256 of the file dhcpd loaded at that
// event and liveSHA that of the file now, "" if unknown. The state says
// whether dhcpd loaded the live file, whatever the drift: not_running; stale
// (a start event, the file changed after it and the two hashes are not known
// to be equal); loaded (a start event and a readable file time, or no event
// and an open gate); else unknown. Drift shows in the gate (reason drift) and
// the drift block.
func dhcpdLoad(st *helperproto.TargetStatus, changed time.Time, changedErr error, loaded time.Time, gate dhcpgate.State, loadedSHA, liveSHA string) dhcpdLoadView {
	v := dhcpdLoadView{State: "unknown", LoadedAt: fmtTime(loaded),
		Gate: dhcpdGateBlock{Open: gate.Open, Reason: string(gate.Reason), Since: fmtTime(gate.Since)}}
	if changedErr == nil {
		v.FileChangedAt = changed.UTC().Format(time.RFC3339Nano)
	}
	if st == nil {
		return v
	}
	if started, err := time.Parse(time.RFC3339Nano, st.StartedAt); err == nil {
		v.StartedAt = started.UTC().Format(time.RFC3339Nano)
	}
	switch {
	case !st.Running:
		v.State = "not_running"
	case !loaded.IsZero() && changedErr == nil && changed.After(loaded) && (loadedSHA == "" || loadedSHA != liveSHA):
		v.State = "stale"
	case !loaded.IsZero() && changedErr == nil, gate.Open:
		v.State = "loaded"
	}
	return v
}

// loadedFileSHA is the sha256 of the file dhcpd loaded, as NoteLoadedFile
// stored it in the start event's detail; "" if none.
func loadedFileSHA(e store.DhcpEvent) string {
	var d loadedDetail
	if json.Unmarshal(e.Detail, &d) != nil {
		return ""
	}
	return d.FileSHA256
}

type loadedDetail struct {
	FileSHA256 string `json:"file_sha256"`
}

// NoteLoadedFile stores, in dhcpd's latest dhcpd-started event, the sha256 of
// the live file that dhcpd loaded, so that a later chmod or identical rewrite
// does not read as stale (#169). It stores nothing unless the file has not
// changed since that event. The event's first hash stays; concurrent calls
// store the same value.
func (s *Server) NoteLoadedFile(ctx context.Context) {
	st := s.dhcpdStatus(ctx)
	if st == nil || !st.Running {
		return
	}
	e, ok := s.dhcpdStarted(ctx, st)
	if !ok || loadedFileSHA(e) != "" {
		return
	}
	before, err := fileChangedAt(s.cfg.LiveFile)
	if err != nil {
		s.log.Warn("loaded file not hashed", "err_type", errType(err))
		return
	}
	b, err := s.readLive()
	if err != nil {
		s.log.Warn("loaded file not hashed", "err_type", errType(err))
		return
	}
	if s.loadedReadHook != nil {
		s.loadedReadHook()
	}
	after, err := fileChangedAt(s.cfg.LiveFile)
	if err != nil {
		s.log.Warn("loaded file not hashed", "err_type", errType(err))
		return
	}
	if !before.Equal(after) || before.After(e.Time) {
		return
	}
	sum := sha256.Sum256(b)
	detail, err := json.Marshal(loadedDetail{FileSHA256: hex.EncodeToString(sum[:])})
	if err == nil {
		err = s.store.DhcpEventDetailSet(ctx, e.ID, detail)
	}
	if err != nil {
		s.log.Error("dhcpd loaded file hash not stored", "err_type", errType(err))
	}
}
