package leases

import "time"

// Notes a snapshot may carry: how its read came about.
const (
	NoteEditedWhileStopped = "edited-while-stopped"
	NoteWatchRearmed       = "watch-rearmed"
	NoteSafetyNet          = "safety-net"
)

// Source says which file state a snapshot was read from.
type Source struct {
	Inode          uint64     `json:"inode"`
	Size           int64      `json:"size"`
	MTime          time.Time  `json:"mtime"`
	ReadAt         *time.Time `json:"read_at"`
	DhcpdStartedAt *time.Time `json:"dhcpd_started_at"`
}

// Snapshot is the body of PUT /v1/leases: the whole parsed dhcpd.leases.
type Snapshot struct {
	Source             Source    `json:"source"`
	AuthoringByteOrder string    `json:"authoring_byte_order"`
	ServerDUID         string    `json:"server_duid"`
	Truncated          bool      `json:"truncated"`
	Leases             []Lease   `json:"leases"`
	Findings           []Finding `json:"findings"`
	Notes              []string  `json:"notes"`
}
