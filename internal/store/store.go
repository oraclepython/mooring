// Package store is Mooring's persistent store: append-only revisions of the
// configuration model, the single draft, API tokens and the audit log. The
// API sees only this package's types, never ent's.
package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Errors returned by Store methods.
var (
	// ErrStale means the draft head moved since the caller read it.
	ErrStale = errors.New("store: draft head is stale")
	// ErrNotEmpty means an import was attempted on a store that has revisions.
	ErrNotEmpty = errors.New("store: not empty")
	// ErrNotFound means the requested revision, draft or token does not exist.
	ErrNotFound = errors.New("store: not found")
	// ErrDraftNotEmpty means a rollback was attempted with pending changes.
	ErrDraftNotEmpty = errors.New("store: the draft has changes")
	// ErrDuplicate means a row with the same unique key already exists.
	ErrDuplicate = errors.New("store: duplicate")
	// ErrModelVersion means a revision carries a model version this build
	// does not know.
	ErrModelVersion = errors.New("store: unknown model version")
	// ErrOperationKey means another operation holds the idempotency key.
	ErrOperationKey = errors.New("store: the operation key is in use")
)

// Cause says why a revision was created.
type Cause string

// Revision causes.
const (
	// CauseImport marks the revision created by importing the live file.
	CauseImport Cause = "import"
	// CauseDraft marks a revision created by an accepted draft change.
	CauseDraft Cause = "draft"
	// CauseRollback marks a revision created by restoring an earlier
	// deployment: a copy of that state whose parent is the revision that
	// was deployed. History is never rewound.
	CauseRollback Cause = "rollback"
	// CauseReconcile marks a revision created by recording a hand-edited
	// live file (POST /v1/reconcile): its parent is the base it replaced.
	CauseReconcile Cause = "reconcile"
)

// Revision is one immutable snapshot of the model. The store assigns ID,
// ParentID, CreatedAt and Cause; callers supply the rest.
type Revision struct {
	// ID is the revision's UUIDv7. The store makes one, unless the caller of
	// a method that creates the revision passes it.
	ID string
	// ParentID is the previous head, empty for the import revision.
	ParentID string
	// Model is the JSON from model.Model.MarshalJSON, stored untouched.
	// Revisions lists omit it.
	Model []byte
	// ModelVersion is the model JSON's model_version.
	ModelVersion int
	// RenderedSHA256 is the hex SHA-256 of the render.SelfCheck output.
	RenderedSHA256 string
	// CreatedAt is when the store created the revision (UTC).
	CreatedAt time.Time
	// Cause says why the revision exists.
	Cause Cause
	// Summary is a short human description.
	Summary string
}

// Draft is the pending work: the base (last deployed or imported) revision,
// the head, and the changes that lead from one to the other.
type Draft struct {
	// BaseID is the base revision; HeadID equals it when nothing is pending.
	BaseID string
	// HeadID is the newest revision of the draft.
	HeadID string
	// Changes are the accepted changes in sequence order.
	Changes []Change
}

// Change is one accepted draft change. Reads through Draft never carry body
// values; only Commit takes them and DraftOps returns them.
type Change struct {
	// Seq is the change's 1-based position in the draft.
	Seq int
	// Method is the HTTP method of the request.
	Method string
	// Path is the request path.
	Path string
	// Summary describes the request without body values.
	Summary string
	// Result describes the outcome.
	Result string
	// RevisionID is the revision the change produced; the store sets it.
	RevisionID string
	// Renames maps the old to the new names of the hosts the change
	// renamed; nil when it renamed none.
	Renames map[string]string
	// Body is the single request's effective body, key secrets verbatim;
	// set by callers of Commit, never filled by Draft.
	Body json.RawMessage
	// Ops are a batch's ordered operations; nil otherwise. Never filled by
	// Draft.
	Ops []Op
	// Staged is set by callers of Commit, never filled by Draft: stored in
	// the same transaction, its ETag set by Commit to the new revision's.
	Staged *LifecycleStaged
}

// Op is one stored request of a draft change: replayed onto another base
// by reconcile and the drift trial merge. Body is the effective request
// body (ids the API assigned included; key secrets verbatim).
type Op struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// Operation kinds and statuses.
const (
	// OperationBatch is the kind of a batch of changes.
	OperationBatch = "batch"
	// OperationDNSRecords is the kind of the DNS records work of a host that
	// went stale or active again.
	OperationDNSRecords = "dns-records"
	// OperationChangeSet is the kind of a change set: changes staged and put
	// live as one operation.
	OperationChangeSet = "change-set"
	// OperationDeployment is the kind of a deployment or a restore; its id is
	// the deployment's.
	OperationDeployment = "deployment"
	// OperationRunning marks an operation whose work is not finished.
	OperationRunning = "running"
	// OperationDone marks an operation whose work is stored.
	OperationDone = "done"
	// OperationCancelled marks an operation that was given up.
	OperationCancelled = "cancelled"
	// OperationFailed marks an operation that ended without doing its work.
	OperationFailed = "failed"
	// OperationNeedsAttention marks an operation that waits for a person.
	OperationNeedsAttention = "needs_attention"
)

// OperationUpdate is a change of one operation's status and result.
type OperationUpdate struct {
	ID         string
	From       []string // the statuses it may have now
	Status     string
	Result     []byte     // replaces the result; nil clears it
	FinishedAt *time.Time // stored as given: nil clears it
}

// OperationQuery filters and windows OperationPage. An empty Kind or Status
// means all; a Limit of 0 or less means no limit.
type OperationQuery struct {
	Kind, Status  string
	Limit, Offset int
}

// Operation records one operation: running until its work ended, then done,
// failed or cancelled, or needs_attention while a person has to say. Result
// is the masked answer or the state of the work, never the
// request.
type Operation struct {
	// ID is a UUIDv7 the caller makes.
	ID     string
	Kind   string
	Status string
	// Key is the idempotency key; "" means none.
	Key        string
	BodySHA256 string
	ETag       string
	Result     json.RawMessage
	CreatedAt  time.Time
	Subject    string     // the id of what it is about; "" for a batch
	FinishedAt *time.Time // nil while running, and for rows older than leg 30
}

// DriftKind is the classification of a live-file check.
type DriftKind string

// Drift kinds.
const (
	DriftClear       DriftKind = "clear"
	DriftReformatted DriftKind = "reformatted"
	DriftUnparseable DriftKind = "unparseable"
	DriftDrift       DriftKind = "drift"
)

// DriftChange is one entity field a drift changed.
type DriftChange struct {
	EntityID string `json:"entity_id"`
	Field    string `json:"field"`
}

// DriftEvent is one recorded check result.
type DriftEvent struct {
	ID           string
	DetectedAt   time.Time
	Kind         DriftKind
	LiveSHA256   string
	Inode        uint64
	BaseRevision string
	Diff         json.RawMessage // masked semantic diff; nil unless Kind == DriftDrift
	Changed      []DriftChange
	ParseError   string // masked; only for DriftUnparseable
	ResolvedAt   *time.Time
	ResolvedBy   string // "reconcile" | "deployment" | "edit-back" | ""
}

// Defaults of the session lifetimes; the Mooring settings carry the values in use.
const (
	DefaultSessionIdle = 30 * time.Minute
	DefaultSessionMax  = 12 * time.Hour
)

// AuditEntry is one audited request: never a body or a value.
type AuditEntry struct {
	// Time is when the request was handled.
	Time time.Time
	// TokenID identifies the bearer token used, empty if none.
	TokenID string
	// Method is the HTTP method.
	Method string
	// Path is the request path.
	Path string
	// Status is the HTTP status code returned.
	Status int
	// LiveSHA256 is the hex SHA-256 of the live file the request read
	// (POST /v1/live/adopt), empty otherwise; never the file's content.
	LiveSHA256 string
	// Count is how many requests the row stands for: 1 (also when zero)
	// for an ordinary row, more for the aggregate of unauthenticated
	// requests (method "*", path "unauthenticated").
	Count int
	// Remotes is the number of distinct remote addresses behind an
	// aggregate row, 0 for an ordinary row.
	Remotes int
	// Via is how the request authenticated: "bearer", "session", or empty
	// for an unauthenticated aggregate row.
	Via string
}

// TokenInfo describes a bearer token without its hash.
type TokenInfo struct {
	// ID identifies the token in the audit log.
	ID string
	// CreatedAt is when the token was created.
	CreatedAt time.Time
	// Scope limits what the token may do: "" is full access, "leases" only
	// PUT /v1/leases.
	Scope string
}

// HelperCursor is where the API stands in the helper's event spool: the
// spool's epoch ("" = unknown, from before leg 20) and the seq of the last
// event stored from it (leg 20).
type HelperCursor struct {
	Epoch string
	After uint64
}

// DhcpEvent is one event received from the helper's stream. Seq is 0 for an
// event the server synthesised (a gap).
type DhcpEvent struct {
	ID                          string
	Seq                         uint64
	Type                        string
	Time                        time.Time
	Source, IP, MAC, Name, Line string
	Detail                      json.RawMessage
	ReceivedAt                  time.Time
}

// DNSJob is one queued unit of DNS work; one row per Kind and Target.
type DNSJob struct {
	ID, Kind, Target, Actor, LastError string // Actor: token id of a manual remove, "" otherwise
	NotBefore, Created                 time.Time
	Attempts                           int
	Rev                                int // bumped by every merged enqueue; DNSJobDone only deletes the rev it ran
}

// DNSFinding is one thing DNS reconciliation found wrong.
type DNSFinding struct {
	ID, Zone, Name, Type, Value, Kind, Detail, HostID string
	FirstSeen, LastSeen                               time.Time
	ResolvedAt                                        *time.Time
}

// DNSFindingQuery filters and pages DNSFindings (LastSeen desc, ID desc).
type DNSFindingQuery struct {
	Kind, Zone string
	HostID     string
	Open       bool      // true: only ResolvedAt == nil
	BeforeTime time.Time // page cursor: rows strictly older than (BeforeTime, BeforeID) by LastSeen
	BeforeID   string
	Limit      int // 1..1000
	Offset     int // rows skipped after filter and order; 0: none
}

// DNSOwned is a DNS record Mooring manages.
type DNSOwned struct{ Zone, Name, Type, Value, HostID string }

// DhcpEventQuery filters DhcpEvents. Zero values mean unbounded.
type DhcpEventQuery struct {
	Types      []string
	IP, MAC    string
	Since      time.Time // inclusive
	Until      time.Time // exclusive
	BeforeTime time.Time // page cursor: rows strictly older than (BeforeTime, BeforeID)
	BeforeID   string    // used only together with BeforeTime (ignored when BeforeTime is zero)
	Limit      int       // 1..1000
	Offset     int       // rows skipped after filter and order; 0: none
}

// HistoryChange is one field change of a history entry, masked.
type HistoryChange struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// HistoryEntry is one entity's change in one applied change (design §7).
type HistoryEntry struct {
	ID, DeploymentID, RevisionID, Cause, By, Actor, Via, Entity, Kind, Name, MAC, Action, Reason string
	Time                                                                                         time.Time
	IPs                                                                                          []string
	Changes                                                                                      []HistoryChange
	Before, After                                                                                json.RawMessage // nil = null
}

// HistoryQuery filters ListHistory. Zero values mean unbounded.
type HistoryQuery struct {
	Q, Entity, By, Cause, DeploymentID, RevisionID string
	Since                                          time.Time // inclusive
	Until                                          time.Time // exclusive
	BeforeTime                                     time.Time // page cursor: rows strictly older than (BeforeTime, BeforeID)
	BeforeID                                       string    // used only together with BeforeTime (ignored when BeforeTime is zero)
	Limit                                          int       // 1..1000
	Offset                                         int       // rows skipped after filter and order; 0: none
}

// HistoryGap records that the change history may be incomplete (leg 21).
type HistoryGap struct {
	ID           string    // UUIDv7, set by HistoryGapAdd
	Time         time.Time // set to now (UTC) by HistoryGapAdd when zero
	Kind         string    // HistoryGapBackfillFailed, HistoryGapHookFailed or HistoryGapNotRecorded
	DeploymentID string    // "" when not about one deployment
	RevisionID   string    // "" when not about one revision
	Detail       string    // masked by the caller; cut to 512 bytes
}

// Preserved is the record of a preserved copy (leg 27). No retention rule
// reads it, and it outlives the deployment it was taken from.
type Preserved struct {
	ID, Note, RevisionID, DeploymentID, RenderedSHA256 string // DeploymentID "" when the state had none
	ManifestSHA256                                     string // of the copy's manifest.json
	Created                                            time.Time
	Size                                               int64
}

// Kinds of HistoryGap.
const (
	HistoryGapBackfillFailed = "backfill-failed"
	HistoryGapHookFailed     = "hook-failed"
	HistoryGapNotRecorded    = "not-recorded"
)

// LeaseRow is one lease binding, current or (with EndedAt) ended.
type LeaseRow struct {
	ID, Address, ClientKey, SubnetID string
	Statements                       json.RawMessage
	Starts, Ends, Cltt               *time.Time
	FirstSeen, LastSeen              time.Time
	EndedAt                          *time.Time // history only
	EndState                         string     // history only
}

// LeaseSync records one read of dhcpd.leases.
type LeaseSync struct {
	ID                 int
	At, ReadAt, MTime  time.Time
	Inode              uint64
	Size               int64
	DhcpdStartedAt     *time.Time
	AuthoringByteOrder string
	ServerDUID         string
	Counts, Findings   json.RawMessage
}

// DeploymentStatus says where a deployment stands or how it ended.
type DeploymentStatus string

// Deployment statuses.
const (
	// DeploymentRunning is a deployment in progress; a row left running
	// at startup is marked DeploymentInterrupted.
	DeploymentRunning DeploymentStatus = "running"
	// DeploymentApplied is a deployment whose file dhcpd now serves.
	DeploymentApplied DeploymentStatus = "applied"
	// DeploymentFailed is a deployment refused or failed before the live
	// file changed: nothing changed.
	DeploymentFailed DeploymentStatus = "failed"
	// DeploymentRestored is a deployment that failed after the install;
	// the backup was put back and dhcpd came up on it.
	DeploymentRestored DeploymentStatus = "restored"
	// DeploymentRestoreFailed is a deployment that failed after the
	// install and whose restore failed too: dhcpd may be down or serving
	// an untested file.
	DeploymentRestoreFailed DeploymentStatus = "restore_failed"
	// DeploymentInterrupted is a deployment the API stopped in the middle
	// of (a crash or restart); the live file may hold either revision.
	DeploymentInterrupted DeploymentStatus = "interrupted"
)

// Deployment is one run of the deployment pipeline. The store assigns ID;
// Problems never hold a secret.
type Deployment struct {
	// ID is the deployment's UUIDv7.
	ID string
	// RevisionID is the revision whose rendering was installed.
	RevisionID string
	// Status says where the deployment stands.
	Status DeploymentStatus
	// RenderedSHA256 is the hex SHA-256 of the installed rendering.
	RenderedSHA256 string
	// Backup is the backup file's name, empty when none was made.
	Backup string
	// RecordOnly: the revision was recorded without installing (its rendering equalled the base's).
	RecordOnly bool
	// Problems are the first problem lines of the failed step,
	// secret-masked; nil when there are none.
	Problems []string
	// Started is when the deployment started (UTC).
	Started time.Time
	// Finished is when it ended; zero while it runs.
	Finished time.Time
}

// Store is the persistent store used by the API.
type Store interface {
	// SnapshotTo writes a consistent copy of the database to the new file
	// path (mode 0600). An existing file is an error and stays untouched; on
	// any later failure the file is removed.
	SnapshotTo(ctx context.Context, path string) error
	// Empty reports whether the store has no revisions.
	Empty(ctx context.Context) (bool, error)
	// Import stores rev as the first revision and makes it the draft's base
	// and head. It returns ErrNotEmpty unless the store is empty.
	Import(ctx context.Context, rev Revision) (Revision, error)
	// Draft returns the draft, or ErrNotFound before the first import.
	Draft(ctx context.Context) (Draft, error)
	// OnDraftChange registers f to run, synchronously, after every committed
	// transaction that moved the draft's base or head (Import, Commit, Reset,
	// Adopt, Rollback, Reconcile, ReconcileRebase); f must not block.
	// Register before serving: it is not safe to call concurrently with them.
	OnDraftChange(f func())
	// DraftOps returns the draft's stored operations since the base, in
	// order (a batch change expands to its ops), and whether every change is
	// replayable (false when any change predates the stored operations:
	// body NULL and no ops). An empty draft is replayable with no ops.
	DraftOps(ctx context.Context) (ops []Op, replayable bool, err error)
	// DriftRecord stores e (ID and DetectedAt set by the store when empty)
	// and returns it. With resolveBy not empty, every unresolved
	// drift/unparseable event is marked resolved now with it, in the same
	// transaction: on an error nothing is stored or resolved.
	DriftRecord(ctx context.Context, e DriftEvent, resolveBy string) (DriftEvent, error)
	// DriftCurrent returns the latest event, or ErrNotFound when none.
	DriftCurrent(ctx context.Context) (DriftEvent, error)
	// DriftPrune deletes the events detected before before, except the one
	// DriftCurrent returns, and returns how many.
	DriftPrune(ctx context.Context, before time.Time) (int, error)
	// Revision returns one revision with its model.
	Revision(ctx context.Context, id string) (Revision, error)
	// Revisions lists all revisions newest first, without their models.
	Revisions(ctx context.Context) ([]Revision, error)
	// Commit stores rev as the new draft head with change ch, in one
	// transaction. It returns ErrStale if the head is not expectHead.
	Commit(ctx context.Context, expectHead string, rev Revision, ch Change) (Draft, error)
	// CommitOperation is Commit and the operation row op in one transaction.
	// With ch nil the draft does not change and rev is ignored: only the row
	// is written and the current draft returned. A row holding op.Key that
	// was created before keyCut loses the key; a younger one makes it return
	// ErrOperationKey and store nothing.
	CommitOperation(ctx context.Context, keyCut time.Time, expectHead string, rev Revision, ch *Change, op Operation) (Draft, error)
	// OperationByKey returns the operation holding key that was created at or
	// after since; ErrNotFound otherwise, also for the key "".
	OperationByKey(ctx context.Context, key string, since time.Time) (Operation, error)
	// OperationGet returns one operation; ErrNotFound if none.
	OperationGet(ctx context.Context, id string) (Operation, error)
	// OperationsRunning lists the running operations of kind, oldest first.
	OperationsRunning(ctx context.Context, kind string) ([]Operation, error)
	// OperationUpdate changes an operation that is in one of the From
	// statuses, and reports whether it did: false, and nothing written, when
	// it is missing or in another status.
	OperationUpdate(ctx context.Context, u OperationUpdate) (bool, error)
	// OperationPage lists operations newest first (created_at, then id), with
	// the total that match q.
	OperationPage(ctx context.Context, q OperationQuery) ([]Operation, int, error)
	// OperationPrune deletes the operations created before before, except
	// those running or needing attention, and returns how many.
	OperationPrune(ctx context.Context, before time.Time) (int, error)
	// Reset sets the head back to the base and clears the changes. It
	// returns ErrStale if the head is not expectHead.
	Reset(ctx context.Context, expectHead string) (Draft, error)
	// Adopt makes the draft head the new base and clears the changes, in
	// one transaction; revisions are kept. It returns ErrStale if the head
	// is not expectHead.
	Adopt(ctx context.Context, expectHead string) (Draft, error)
	// Rollback stores rev as a new revision with cause CauseRollback and
	// the current base as its parent, and makes it both base and head, in
	// one transaction. It returns ErrStale if the head is not expectHead
	// and ErrDraftNotEmpty if the draft has changes.
	Rollback(ctx context.Context, expectHead string, rev Revision) (Revision, error)
	// Reconcile is Rollback with cause CauseReconcile: rev, the live file
	// recorded, becomes base and head with the current base as its parent.
	Reconcile(ctx context.Context, expectHead string, rev Revision) (Revision, error)
	// ReconcileRebase stores base (cause reconcile, parent the old base) and
	// head (cause draft, parent base), makes them the draft's base and head and
	// re-points every existing draft change to head, in one transaction.
	// ErrStale when expectHead is not the head.
	ReconcileRebase(ctx context.Context, expectHead string, base, head Revision) (Draft, error)
	// AdoptDeployment is Adopt and DeploymentUpdate(d) in one transaction.
	AdoptDeployment(ctx context.Context, expectHead string, d Deployment) (Draft, error)
	// RollbackDeployment is Rollback and DeploymentUpdate(d) in one transaction.
	RollbackDeployment(ctx context.Context, expectHead string, rev Revision, d Deployment) (Revision, error)
	// Audit appends an audit log entry.
	Audit(ctx context.Context, e AuditEntry) error
	// AuditPrune deletes the audit rows older than before and returns how
	// many; it touches no other table. It deletes in batches, and on an
	// error returns the rows already deleted.
	AuditPrune(ctx context.Context, before time.Time) (int, error)
	// TokenCreate creates a bearer token and returns its ID and plaintext;
	// only the plaintext's SHA-256 is stored.
	TokenCreate(ctx context.Context) (id, plaintext string, err error)
	// TokenCreateScoped is TokenCreate for a token limited to scope.
	TokenCreateScoped(ctx context.Context, scope string) (id, plaintext string, err error)
	// TokenScope returns a token's scope; ErrNotFound if it does not exist.
	TokenScope(ctx context.Context, id string) (string, error)
	// LeasesApply replaces the leases table with current, appends ended to
	// lease_history, records sync, and deletes history rows whose ended_at is
	// before pruneBefore (zero time: none) — all in one transaction. It returns
	// the number of history rows pruned.
	LeasesApply(ctx context.Context, sync LeaseSync, current, ended []LeaseRow, pruneBefore time.Time) (pruned int, err error)
	// Leases lists the current leases of a subnet ("" = all) by address.
	Leases(ctx context.Context, subnetID string) ([]LeaseRow, error)
	// LeaseGet returns a current or ended lease; ErrNotFound if in neither.
	LeaseGet(ctx context.Context, id string) (row LeaseRow, history bool, err error)
	// LeaseHistory lists ended leases with ended_at >= since, newest first.
	LeaseHistory(ctx context.Context, subnetID string, since time.Time) ([]LeaseRow, error)
	// LeaseSyncLatest returns the newest sync record, if any.
	LeaseSyncLatest(ctx context.Context) (LeaseSync, bool, error)
	// LeaseHistoryPrune deletes history rows ended before before.
	LeaseHistoryPrune(ctx context.Context, before time.Time) (int, error)
	// LeasesSetSubnets updates subnet_id of the named leases rows, in one
	// transaction.
	LeasesSetSubnets(ctx context.Context, subnetByLease map[string]string) error
	// DhcpEventRecord stores a helper event unless its id exists (then
	// stored is false). When e.Seq > 0 the cursor's after becomes e.Seq (its
	// epoch is kept) in the same transaction, also for a duplicate.
	// ReceivedAt is stored as given (now when zero).
	DhcpEventRecord(ctx context.Context, e DhcpEvent) (stored bool, err error)
	// DhcpEventRecordAt stores e unless its id exists and, when cur is not
	// nil, sets the cursor to *cur in the same transaction (also for a
	// duplicate). cur nil leaves the cursor alone. ReceivedAt is stored as
	// given (now when zero).
	DhcpEventRecordAt(ctx context.Context, e DhcpEvent, cur *HelperCursor) (stored bool, err error)
	// DhcpEventHelperCursor returns the stored cursor; zero when none.
	DhcpEventHelperCursor(ctx context.Context) (HelperCursor, error)
	// DhcpEventCursorSet sets the cursor.
	DhcpEventCursorSet(ctx context.Context, c HelperCursor) error
	// DhcpEventCursor returns the seq of the last event stored with seq > 0,
	// 0 when none.
	DhcpEventCursor(ctx context.Context) (uint64, error)
	// DhcpEvents lists events newest first (time DESC, id DESC); Limit must
	// be 1..1000.
	DhcpEvents(ctx context.Context, q DhcpEventQuery) ([]DhcpEvent, error)
	// DhcpEventsCount counts the rows the query matches, ignoring its cursor and limit.
	DhcpEventsCount(ctx context.Context, q DhcpEventQuery) (int, error)
	// DhcpEventGet returns one event by id; ErrNotFound if none.
	DhcpEventGet(ctx context.Context, id string) (DhcpEvent, error)
	// DhcpEventLatest returns the newest event of a type with time >=
	// notBefore (zero = any); false when there is none.
	DhcpEventLatest(ctx context.Context, typ string, notBefore time.Time) (DhcpEvent, bool, error)
	// DhcpEventDetailSet sets the detail of one event; ErrNotFound if none.
	DhcpEventDetailSet(ctx context.Context, id string, detail json.RawMessage) error
	// DhcpEventBefore returns the event with the newest received_at strictly
	// before receivedAt; false when there is none.
	DhcpEventBefore(ctx context.Context, receivedAt time.Time) (DhcpEvent, bool, error)
	// DhcpEventsPrune deletes events with time before before, except the
	// newest dhcpd-started (loaded_at needs it for the whole dhcpd run, leg
	// 21); the cursor is untouched.
	DhcpEventsPrune(ctx context.Context, before time.Time) (int, error)
	// DNSJobEnqueue stores j, merging into an existing job of the same Kind
	// and Target (earlier NotBefore wins); it returns the stored job.
	DNSJobEnqueue(ctx context.Context, j DNSJob) (DNSJob, error)
	// DNSJobNext returns the due job (NotBefore <= now) with the smallest NotBefore.
	DNSJobNext(ctx context.Context, now time.Time) (DNSJob, bool, error)
	// DNSJobDone deletes the job when its Rev is still rev; when a newer
	// trigger merged meanwhile the row stays, due now. ErrNotFound when unknown.
	DNSJobDone(ctx context.Context, id string, rev int) error
	// DNSJobFailed counts an attempt, stores lastErr and moves NotBefore to retryAt.
	DNSJobFailed(ctx context.Context, id, lastErr string, retryAt time.Time) error
	// DNSJobsLeft counts how many of the jobs ids still exist.
	DNSJobsLeft(ctx context.Context, ids []string) (int, error)
	// DNSJobs lists all jobs by NotBefore, Created.
	DNSJobs(ctx context.Context) ([]DNSJob, error)
	// DNSFindingUpsert stores f by (Zone, Name, Type, Value, Kind), reopening a resolved one.
	DNSFindingUpsert(ctx context.Context, f DNSFinding) (DNSFinding, error)
	// DNSFindingsResolveExcept resolves the zone's open findings whose id is not in keep.
	DNSFindingsResolveExcept(ctx context.Context, zone string, keep []string, at time.Time) error
	// DNSFindingsResolveZonesExcept resolves open findings of zones not in zones (zone "" is never touched).
	DNSFindingsResolveZonesExcept(ctx context.Context, zones []string, at time.Time) error
	// DNSFindingResolve resolves one finding; an unknown id is not an error.
	DNSFindingResolve(ctx context.Context, id string, at time.Time) error
	// DNSFindings lists findings newest first.
	DNSFindings(ctx context.Context, q DNSFindingQuery) ([]DNSFinding, error)
	// DNSFindingsCount counts the rows the query matches, ignoring its cursor and limit.
	DNSFindingsCount(ctx context.Context, q DNSFindingQuery) (int, error)
	// DNSFindingGet returns one finding; ErrNotFound when unknown.
	DNSFindingGet(ctx context.Context, id string) (DNSFinding, error)
	// DNSOwnedSet replaces the zone's owned records with rs.
	DNSOwnedSet(ctx context.Context, zone string, rs []DNSOwned) error
	// DNSOwned lists the zone's owned records by Name, Type, Value.
	DNSOwned(ctx context.Context, zone string) ([]DNSOwned, error)
	// RecordHistory stores history entries in one transaction, all or
	// nothing; an empty slice is a no-op.
	RecordHistory(ctx context.Context, es []HistoryEntry) error
	// ListHistory lists entries newest first (time DESC, id DESC); Limit
	// must be 1..1000.
	ListHistory(ctx context.Context, q HistoryQuery) ([]HistoryEntry, error)
	// HistoryCount counts the rows the query matches, ignoring its cursor and limit.
	HistoryCount(ctx context.Context, q HistoryQuery) (int, error)
	// GetHistory returns one entry by id; ErrNotFound if none.
	GetHistory(ctx context.Context, id string) (HistoryEntry, error)
	// HistoryGapAdd stores g with a new UUIDv7 id (and now as Time when zero) and returns it.
	HistoryGapAdd(ctx context.Context, g HistoryGap) (HistoryGap, error)
	// HistoryGaps lists the newest limit gaps, newest first (time DESC, id DESC); limit 1..1000.
	HistoryGaps(ctx context.Context, limit int) ([]HistoryGap, error)
	// HistoryGapExists reports whether a gap names deploymentID (when non-empty), else revisionID.
	HistoryGapExists(ctx context.Context, deploymentID, revisionID string) (bool, error)
	// PreservedAdd stores p under the caller's ID.
	PreservedAdd(ctx context.Context, p Preserved) error
	// PreservedGet returns one preserved record; ErrNotFound if it does
	// not exist.
	PreservedGet(ctx context.Context, id string) (Preserved, error)
	// PreservedPage lists the preserved records, newest first (by Created,
	// then ID), from offset, at most limit of them (0 = all), with the total.
	PreservedPage(ctx context.Context, limit, offset int) ([]Preserved, int, error)
	// PreservedDelete removes a preserved record; ErrNotFound if it does
	// not exist.
	PreservedDelete(ctx context.Context, id string) error
	// LatestHistory returns, for each of entities that has history, its newest entry
	// (time DESC, id DESC). Entities without history are absent from the map.
	LatestHistory(ctx context.Context, entities []string) (map[string]HistoryEntry, error)
	// PruneHistory deletes entries with time before before.
	PruneHistory(ctx context.Context, before time.Time) (int, error)
	// HistoryEmpty reports whether there are no history entries.
	HistoryEmpty(ctx context.Context) (bool, error)
	// TokenCheck reports whether plaintext is a stored token, and its ID.
	TokenCheck(ctx context.Context, plaintext string) (id string, ok bool, err error)
	// TokenList lists the tokens oldest first: IDs and creation times,
	// never hashes.
	TokenList(ctx context.Context) ([]TokenInfo, error)
	// TokenDelete deletes a token; ErrNotFound if it does not exist.
	TokenDelete(ctx context.Context, id string) error
	// SessionCreate opens a web session for the token and returns its
	// cookie value (32 random bytes, base64url); only its SHA-256 is stored.
	SessionCreate(ctx context.Context, tokenID string, now time.Time) (plaintext string, err error)
	// SessionCheck reports whether plaintext is a live session: it exists,
	// its token still exists, now is before last seen + idle and
	// before creation + max. An expired session is deleted. With
	// touch, last seen becomes now. expires is the earlier of the two
	// limits.
	SessionCheck(ctx context.Context, plaintext string, now time.Time, touch bool, idle, max time.Duration) (tokenID string, expires time.Time, ok bool, err error)
	// SessionDelete ends a session; no error if it does not exist.
	SessionDelete(ctx context.Context, plaintext string) error
	// SessionPrune deletes the sessions SessionCheck would refuse: last seen
	// at or before idleBefore, or created at or before createdBefore. It
	// returns how many.
	SessionPrune(ctx context.Context, idleBefore, createdBefore time.Time) (int, error)
	// DeploymentBegin stores d, whose ID the caller made (a UUIDv7), and op,
	// whose ID must be d.ID, in one transaction.
	DeploymentBegin(ctx context.Context, d Deployment, op Operation) error
	// DeploymentFinish stores e in one transaction and returns the draft after
	// it (also when it did not move) and the stored notification.
	// ErrOperationMoved, and nothing stored, when e.Operation's row is in none
	// of its From; Adopt's and Rollback's errors when e moves the draft.
	DeploymentFinish(ctx context.Context, e DeploymentEnd) (Draft, *Notification, error)
	// DeploymentCreate stores d with a new ID and returns it.
	DeploymentCreate(ctx context.Context, d Deployment) (Deployment, error)
	// DeploymentUpdate stores d's Status, Backup, Problems and Finished;
	// ErrNotFound if no deployment has d.ID.
	DeploymentUpdate(ctx context.Context, d Deployment) error
	// DeploymentGet returns one deployment; ErrNotFound if it does not
	// exist.
	DeploymentGet(ctx context.Context, id string) (Deployment, error)
	// DeploymentList lists the deployments newest first.
	DeploymentList(ctx context.Context) ([]Deployment, error)
	// DeploymentPage lists the deployments matching q, newest first (by
	// Started, then ID). q empty matches all, else it is a case-insensitive
	// literal substring of the ID, revision ID, status or backup. It returns
	// at most limit of them (0 = no limit) from offset, and the number of
	// all that match.
	DeploymentPage(ctx context.Context, q string, limit, offset int) ([]Deployment, int, error)
	// DeploymentLatestApplied returns the newest (by Started, then ID) applied
	// deployment that installed a file (not record-only); false when none.
	DeploymentLatestApplied(ctx context.Context) (Deployment, bool, error)
	// DeploymentDelete deletes one deployment that is not running;
	// ErrNotFound when nothing was deleted.
	DeploymentDelete(ctx context.Context, id string) error
	// WatchCreate stores w with a new ID and Created; ErrDuplicate on type+target_kind+target.
	WatchCreate(ctx context.Context, w Watch) (Watch, error)
	// WatchGet returns one watch; ErrNotFound if absent.
	WatchGet(ctx context.Context, id string) (Watch, error)
	// WatchList lists the matching watches, Created asc then ID asc ("" = any).
	WatchList(ctx context.Context, q WatchQuery) ([]Watch, error)
	// WatchUpdate stores w's Type, TargetKind, Target and Notify; ErrNotFound, ErrDuplicate.
	WatchUpdate(ctx context.Context, w Watch) (Watch, error)
	// WatchDelete deletes one watch; ErrNotFound if absent.
	WatchDelete(ctx context.Context, id string) error
	// WatchDeleteTarget deletes every watch on the target and returns the deleted.
	WatchDeleteTarget(ctx context.Context, kind, target string) ([]Watch, error)
	// HostLifecycleEnsure inserts the host's row if absent; an existing row is returned unchanged.
	HostLifecycleEnsure(ctx context.Context, hostID string, since time.Time) (HostLifecycle, error)
	// HostLifecycleRetrack sets TrackedSince = since and clears LastSeen; StaleMarked
	// stays, for the engine to clear.
	HostLifecycleRetrack(ctx context.Context, hostID string, since time.Time) error
	// HostSeen records a sighting (creating the row with TrackedSince = at); LastSeen and LastMAC
	// only move forward, moved reports whether they did.
	HostSeen(ctx context.Context, hostID string, at time.Time, mac string) (moved bool, err error)
	// HostMarkStale sets the stale mark; nil clears it. ErrNotFound when the host has no row.
	HostMarkStale(ctx context.Context, hostID string, at *time.Time) error
	// HostTransitionApply stores t in one transaction, all or nothing, and returns the stored notification
	// (nil when t has none). With StaleAt set the host's row is created when absent; clearing the mark of an
	// absent row is ErrNotFound.
	HostTransitionApply(ctx context.Context, t HostTransition) (*Notification, error)
	// HostLifecycles lists every tracked host by id.
	HostLifecycles(ctx context.Context) ([]HostLifecycle, error)
	// HostLifecycleDelete removes the host's row; no error if absent.
	HostLifecycleDelete(ctx context.Context, hostID string) error
	// OutageOpen opens an outage; a no-op while one is open.
	OutageOpen(ctx context.Context, start time.Time, reason string) error
	// OutageClose closes the open outage with End = max(end, Start); a no-op if none.
	OutageClose(ctx context.Context, end time.Time) error
	// OutageAdd stores a closed outage; end <= start stores nothing.
	OutageAdd(ctx context.Context, start, end time.Time, reason string) error
	// Outages lists the outages with End nil or End > since, Start asc.
	Outages(ctx context.Context, since time.Time) ([]Outage, error)
	// LastWatched is max(newest dhcp_events.received_at, newest outage End); false when neither exists.
	LastWatched(ctx context.Context) (time.Time, bool, error)
	// OutagePrune deletes the closed outages with End < before.
	OutagePrune(ctx context.Context, before time.Time) (int, error)
	// OutageCompact merges consecutive closed outages that ended before before when the
	// watched gap between them is under a day: [first start, last end], reason "compacted".
	// Merging only adds unwatched time, under a day per merge. It returns the number of rows removed.
	OutageCompact(ctx context.Context, before time.Time) (int, error)
	// LifecycleStagedGet returns the staged deletion; false when none is stored.
	LifecycleStagedGet(ctx context.Context) (LifecycleStaged, bool, error)
	// LifecycleStagedPut creates or replaces the single staged-deletion row.
	LifecycleStagedPut(ctx context.Context, s LifecycleStaged) error
	// LifecycleStagedClear deletes the staged-deletion row; none is not an error.
	LifecycleStagedClear(ctx context.Context) error
	// LifecycleStagedFinish deletes the staged row and adds n in one transaction. ErrNotFound, and n not
	// added, when there is no staged row.
	LifecycleStagedFinish(ctx context.Context, n Notification) (Notification, error)
	// LifecycleSettingsGet returns the settings, the defaults when none are stored.
	LifecycleSettingsGet(ctx context.Context) (LifecycleSettings, error)
	// LifecycleSettingsPut stores s as Version ifVersion+1; ErrStale unless the stored Version is ifVersion.
	LifecycleSettingsPut(ctx context.Context, s LifecycleSettings, ifVersion int64) (LifecycleSettings, error)
	// MooringSettingsGet returns the Mooring settings, the defaults when none are stored.
	MooringSettingsGet(ctx context.Context) (MooringSettings, error)
	// MooringSettingsPut stores s as Version ifVersion+1; ErrStale unless the stored Version is ifVersion.
	MooringSettingsPut(ctx context.Context, s MooringSettings, ifVersion int64) (MooringSettings, error)
	// NotificationAdd stores n with a new ID; Time = now when zero.
	NotificationAdd(ctx context.Context, n Notification) (Notification, error)
	// Notifications lists newest first (Time desc, ID desc) with the next cursor ("" at the end) and the unread total.
	Notifications(ctx context.Context, q NotificationQuery) (items []Notification, next string, unread int, err error)
	// NotificationsCount counts the rows the query matches, ignoring its cursor and limit.
	NotificationsCount(ctx context.Context, q NotificationQuery) (int, error)
	// NotificationRead marks one read; ErrNotFound if absent, an already read one is unchanged.
	NotificationRead(ctx context.Context, id string, at time.Time) error
	// NotificationReadAll marks every unread notification read and returns how many.
	NotificationReadAll(ctx context.Context, at time.Time) (int, error)
	// NotificationLatest returns the newest notification of typ.
	NotificationLatest(ctx context.Context, typ string) (Notification, bool, error)
	// NotificationPrune deletes the notifications older than before.
	NotificationPrune(ctx context.Context, before time.Time) (int, error)
}
