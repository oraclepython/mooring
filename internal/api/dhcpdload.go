package api

import (
	"time"

	"github.com/oraclepython/mooring/internal/helperproto"
)

// dhcpdLoadView is the dhcpd block of GET /v1/drift: whether dhcpd has
// loaded the live file. State is loaded, stale (the file changed after dhcpd
// started), not_running or unknown. Times are RFC3339Nano UTC, "" if unknown.
type dhcpdLoadView struct {
	State         string `json:"state"`
	StartedAt     string `json:"started_at"`
	FileChangedAt string `json:"file_changed_at"`
}

// dhcpdStartGrace: the wastrachan/dhcpd entrypoint runs chown -R /config on each start, which bumps the file's ctime just after StartedAt.
const dhcpdStartGrace = 10 * time.Second

func dhcpdLoad(st *helperproto.TargetStatus, changed time.Time, changedErr error) dhcpdLoadView {
	v := dhcpdLoadView{State: "unknown"}
	if changedErr == nil {
		v.FileChangedAt = changed.UTC().Format(time.RFC3339Nano)
	}
	if st == nil {
		return v
	}
	started, perr := time.Parse(time.RFC3339Nano, st.StartedAt)
	if perr == nil {
		v.StartedAt = started.UTC().Format(time.RFC3339Nano)
	}
	switch {
	case !st.Running:
		v.State = "not_running"
	case perr != nil || changedErr != nil:
	case changed.After(started.Add(dhcpdStartGrace)):
		v.State = "stale"
	default:
		v.State = "loaded"
	}
	return v
}
