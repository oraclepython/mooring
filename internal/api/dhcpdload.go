package api

import (
	"time"

	"github.com/oraclepython/mooring/internal/dhcpgate"
	"github.com/oraclepython/mooring/internal/helperproto"
)

// dhcpdLoadView is the dhcpd block of GET /v1/drift: whether dhcpd has
// loaded the live file. State is loaded (the gate is open), stale (the file
// changed after dhcpd's own dhcpd-started event), not_running or unknown.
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
// no false stale. The state says whether dhcpd loaded the live file,
// whatever the drift: not_running; stale (a start event and the file changed
// after it); loaded (a start event and a readable file time, or no event and an open gate); else
// unknown. Drift shows in the gate (reason drift) and the drift block.
func dhcpdLoad(st *helperproto.TargetStatus, changed time.Time, changedErr error, loaded time.Time, gate dhcpgate.State) dhcpdLoadView {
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
	case !loaded.IsZero() && changedErr == nil && changed.After(loaded):
		v.State = "stale"
	case !loaded.IsZero() && changedErr == nil, gate.Open:
		v.State = "loaded"
	}
	return v
}
