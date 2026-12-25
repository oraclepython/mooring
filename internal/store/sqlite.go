package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/google/uuid"
	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/auditlog"
	"github.com/oraclepython/mooring/internal/store/ent/deployment"
	"github.com/oraclepython/mooring/internal/store/ent/draftchange"
	"github.com/oraclepython/mooring/internal/store/ent/driftevent"
	"github.com/oraclepython/mooring/internal/store/ent/revision"
	_ "github.com/oraclepython/mooring/internal/store/ent/runtime" // schema hooks
	"github.com/oraclepython/mooring/internal/store/ent/schema"
	"github.com/oraclepython/mooring/internal/store/ent/session"
	"github.com/oraclepython/mooring/internal/store/ent/token"
	_ "modernc.org/sqlite" // registers "sqlite"
)

// dbFile is the database file name inside the data directory.
const dbFile = "mooring.db"

// draftID is the primary key of the single draft row.
const draftID = 1

// pragmas are applied to every connection. Write transactions take the
// write lock at BEGIN, so read-then-write transactions never deadlock.
// busy_timeout comes first so the switch to WAL waits for a lock too.
const pragmas = "_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_txlock=immediate"

// SQLite is the Store backed by an SQLite file through ent.
type SQLite struct {
	db     *sql.DB
	client *ent.Client
	// afterRevision, when set by tests, runs inside Commit's transaction
	// right after the revision insert; an error aborts the commit.
	afterRevision func() error
	// draftChanged, when set, is called after a transaction moved the
	// draft's base or head (OnDraftChange).
	draftChanged func()
}

var _ Store = (*SQLite)(nil)

// Open creates dir (mode 0700) and dir/mooring.db (mode 0600) if needed,
// opens the database and applies pending migrations.
func Open(ctx context.Context, dir string) (*SQLite, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, dbFile)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	if err := enableWAL(ctx, path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?"+pragmas)
	if err != nil {
		return nil, err
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, err
	}
	return &SQLite{db: db, client: ent.NewClient(ent.Driver(entsql.OpenDB(dialect.SQLite, db)))}, nil
}

// enableWAL switches a fresh database file to WAL before the pool opens.
// SQLite does not run the busy handler for the rollback-to-WAL switch, so
// concurrent first opens would fail with SQLITE_BUSY; retry it here, for up
// to the busy timeout. On a file already in WAL this is a no-op.
func enableWAL(ctx context.Context, path string) error {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer db.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var mode string
		err := db.QueryRowContext(ctx, "PRAGMA journal_mode=WAL").Scan(&mode)
		if err == nil && mode == "wal" {
			return nil
		}
		if err == nil {
			err = fmt.Errorf("journal_mode is %q", mode)
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("store: enable WAL: %w", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// SnapshotTo implements Store.
func (s *SQLite) SnapshotTo(ctx context.Context, path string) (err error) {
	// VACUUM INTO accepts an empty file, so creating it here both sets the
	// mode and refuses an existing one.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("store: snapshot: %w", err)
	}
	defer func() {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("store: snapshot: %w", cerr)
		}
		if err != nil {
			os.Remove(path)
		}
	}()
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("store: snapshot: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, "VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("store: snapshot: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("store: snapshot: %w", err)
	}
	return nil
}

// Close closes the database.
func (s *SQLite) Close() error {
	return s.client.Close()
}

// Empty reports whether the store has no revisions.
func (s *SQLite) Empty(ctx context.Context) (bool, error) {
	ok, err := s.client.Revision.Query().Exist(ctx)
	return !ok, err
}

// OnDraftChange registers f, replacing an earlier one.
func (s *SQLite) OnDraftChange(f func()) { s.draftChanged = f }

// draftTx is tx for a transaction that moves the draft's base or head: once
// it is committed, the OnDraftChange hook runs.
func (s *SQLite) draftTx(ctx context.Context, fn func(*ent.Tx) error) error {
	if err := s.tx(ctx, fn); err != nil {
		return err
	}
	s.AnnounceDraft()
	return nil
}

// AnnounceDraft calls the OnDraftChange hook, for a caller of
// CommitOperationIn after its commit.
func (s *SQLite) AnnounceDraft() {
	if s.draftChanged != nil {
		s.draftChanged()
	}
}

// Import stores rev as the first revision, base and head of the draft.
func (s *SQLite) Import(ctx context.Context, rev Revision) (Revision, error) {
	var out Revision
	err := s.draftTx(ctx, func(tx *ent.Tx) error {
		if ok, err := tx.Revision.Query().Exist(ctx); err != nil {
			return err
		} else if ok {
			return ErrNotEmpty
		}
		r, err := createRevision(ctx, tx, rev, "", CauseImport)
		if err != nil {
			return err
		}
		if err := tx.Draft.Create().SetID(draftID).SetBaseRevisionID(r.ID).SetHeadRevisionID(r.ID).Exec(ctx); err != nil {
			return err
		}
		out = fromEnt(r)
		return nil
	})
	return out, err
}

// Draft returns the draft with its changes.
func (s *SQLite) Draft(ctx context.Context) (Draft, error) {
	return readDraft(ctx, s.client)
}

// Revision returns one revision with its model.
func (s *SQLite) Revision(ctx context.Context, id string) (Revision, error) {
	r, err := s.client.Revision.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Revision{}, ErrNotFound
	}
	if err != nil {
		return Revision{}, err
	}
	if r.ModelVersion < 1 || r.ModelVersion > model.ModelVersion {
		return Revision{}, fmt.Errorf("%w: revision %s has %d", ErrModelVersion, id, r.ModelVersion)
	}
	return fromEnt(r), nil
}

// Revisions lists all revisions newest first, without their models.
func (s *SQLite) Revisions(ctx context.Context) ([]Revision, error) {
	rs, err := s.client.Revision.Query().
		Select(revision.FieldID, revision.FieldParentID, revision.FieldModelVersion, revision.FieldRenderedSha256,
			revision.FieldCreatedAt, revision.FieldCause, revision.FieldSummary).
		Order(ent.Desc(revision.FieldCreatedAt), ent.Desc(revision.FieldID)).
		All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Revision, len(rs))
	for i, r := range rs {
		out[i] = fromEnt(r)
		out[i].Model = nil
	}
	return out, nil
}

// Commit stores rev as the new head with change ch, in one transaction.
func (s *SQLite) Commit(ctx context.Context, expectHead string, rev Revision, ch Change) (Draft, error) {
	var out Draft
	err := s.draftTx(ctx, func(tx *ent.Tx) (err error) {
		out, err = s.commitTx(ctx, tx, expectHead, rev, ch)
		return err
	})
	return out, err
}

func (s *SQLite) commitTx(ctx context.Context, tx *ent.Tx, expectHead string, rev Revision, ch Change) (Draft, error) {
	d, err := currentDraft(ctx, tx.Client(), expectHead)
	if err != nil {
		return Draft{}, err
	}
	r, err := createRevision(ctx, tx, rev, d.HeadRevisionID, CauseDraft)
	if err != nil {
		return Draft{}, err
	}
	if s.afterRevision != nil {
		if err := s.afterRevision(); err != nil {
			return Draft{}, err
		}
	}
	n, err := tx.DraftChange.Query().Count(ctx)
	if err != nil {
		return Draft{}, err
	}
	c := tx.DraftChange.Create().SetSeq(n + 1).SetMethod(ch.Method).SetPath(ch.Path).
		SetSummary(ch.Summary).SetResult(ch.Result).SetRevisionID(r.ID)
	if len(ch.Renames) > 0 {
		c.SetRenames(ch.Renames)
	}
	if len(ch.Ops) > 0 {
		ops := make([]schema.Op, len(ch.Ops))
		for i, o := range ch.Ops {
			ops[i] = schema.Op(o)
		}
		c.SetOps(ops)
	} else {
		c.SetBody(string(ch.Body))
	}
	if err := c.Exec(ctx); err != nil {
		return Draft{}, err
	}
	if err := tx.Draft.UpdateOneID(draftID).SetHeadRevisionID(r.ID).Exec(ctx); err != nil {
		return Draft{}, err
	}
	if ch.Staged != nil {
		staged := *ch.Staged
		staged.ETag = `"` + r.ID + `"`
		if err := stagedPutTx(ctx, tx, staged); err != nil {
			return Draft{}, err
		}
	}
	return readDraft(ctx, tx.Client())
}

// Reset sets the head back to the base and clears the changes.
func (s *SQLite) Reset(ctx context.Context, expectHead string) (Draft, error) {
	var out Draft
	err := s.draftTx(ctx, func(tx *ent.Tx) error {
		d, err := currentDraft(ctx, tx.Client(), expectHead)
		if err != nil {
			return err
		}
		if _, err := tx.DraftChange.Delete().Exec(ctx); err != nil {
			return err
		}
		if err := tx.Draft.UpdateOneID(draftID).SetHeadRevisionID(d.BaseRevisionID).Exec(ctx); err != nil {
			return err
		}
		out, err = readDraft(ctx, tx.Client())
		return err
	})
	return out, err
}

// Adopt makes the head the new base and clears the changes, in one
// transaction; no revision is created or removed.
func (s *SQLite) Adopt(ctx context.Context, expectHead string) (Draft, error) {
	var out Draft
	err := s.draftTx(ctx, func(tx *ent.Tx) (err error) {
		out, err = adoptTx(ctx, tx, expectHead)
		return err
	})
	return out, err
}

func adoptTx(ctx context.Context, tx *ent.Tx, expectHead string) (Draft, error) {
	d, err := currentDraft(ctx, tx.Client(), expectHead)
	if err != nil {
		return Draft{}, err
	}
	if _, err := tx.DraftChange.Delete().Exec(ctx); err != nil {
		return Draft{}, err
	}
	if err := tx.Draft.UpdateOneID(draftID).SetBaseRevisionID(d.HeadRevisionID).Exec(ctx); err != nil {
		return Draft{}, err
	}
	return readDraft(ctx, tx.Client())
}

// Rollback stores rev as a CauseRollback revision whose parent is the base
// and makes it the base and the head, in one transaction.
func (s *SQLite) Rollback(ctx context.Context, expectHead string, rev Revision) (Revision, error) {
	return s.rebase(ctx, expectHead, rev, CauseRollback)
}

// Reconcile stores rev as a CauseReconcile revision whose parent is the
// base and makes it the base and the head, in one transaction.
func (s *SQLite) Reconcile(ctx context.Context, expectHead string, rev Revision) (Revision, error) {
	return s.rebase(ctx, expectHead, rev, CauseReconcile)
}

// ReconcileRebase stores base (cause reconcile, parent the old base) and head
// (cause draft, parent base), makes them the draft's base and head and
// re-points every draft change to head, in one transaction.
func (s *SQLite) ReconcileRebase(ctx context.Context, expectHead string, base, head Revision) (Draft, error) {
	var out Draft
	err := s.draftTx(ctx, func(tx *ent.Tx) error {
		d, err := currentDraft(ctx, tx.Client(), expectHead)
		if err != nil {
			return err
		}
		b, err := createRevision(ctx, tx, base, d.BaseRevisionID, CauseReconcile)
		if err != nil {
			return err
		}
		h, err := createRevision(ctx, tx, head, b.ID, CauseDraft)
		if err != nil {
			return err
		}
		if err := tx.DraftChange.Update().SetRevisionID(h.ID).Exec(ctx); err != nil {
			return err
		}
		if err := tx.Draft.UpdateOneID(draftID).SetBaseRevisionID(b.ID).SetHeadRevisionID(h.ID).Exec(ctx); err != nil {
			return err
		}
		out, err = readDraft(ctx, tx.Client())
		return err
	})
	return out, err
}

// rebase stores rev with cause on top of the base and makes it the base and
// the head of an empty draft (Rollback, Reconcile).
func (s *SQLite) rebase(ctx context.Context, expectHead string, rev Revision, cause Cause) (Revision, error) {
	var out Revision
	err := s.draftTx(ctx, func(tx *ent.Tx) (err error) {
		out, err = rebaseTx(ctx, tx, expectHead, rev, cause)
		return err
	})
	return out, err
}

func rebaseTx(ctx context.Context, tx *ent.Tx, expectHead string, rev Revision, cause Cause) (Revision, error) {
	d, err := currentDraft(ctx, tx.Client(), expectHead)
	if err != nil {
		return Revision{}, err
	}
	if d.BaseRevisionID != d.HeadRevisionID {
		return Revision{}, ErrDraftNotEmpty
	}
	r, err := createRevision(ctx, tx, rev, d.BaseRevisionID, cause)
	if err != nil {
		return Revision{}, err
	}
	if err := tx.Draft.UpdateOneID(draftID).SetBaseRevisionID(r.ID).SetHeadRevisionID(r.ID).Exec(ctx); err != nil {
		return Revision{}, err
	}
	return fromEnt(r), nil
}

// Audit appends an audit log entry; a zero Time means now.
func (s *SQLite) Audit(ctx context.Context, e AuditEntry) error {
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if e.Count <= 0 {
		e.Count = 1
	}
	return s.client.AuditLog.Create().SetTime(e.Time.UTC()).SetTokenID(e.TokenID).
		SetMethod(e.Method).SetPath(e.Path).SetStatus(e.Status).SetLiveSha256(e.LiveSHA256).
		SetCount(e.Count).SetRemotes(e.Remotes).SetVia(e.Via).Exec(ctx)
}

// pruneBatch is the most audit rows one AuditPrune statement deletes;
// pruneBatchHook, when set (tests), sees each statement's count.
var (
	pruneBatch     = 10000
	pruneBatchHook func(int)
)

// AuditPrune deletes the audit rows older than before, in statements of at
// most pruneBatch rows (oldest IDs first) until none is left, so a large
// backlog never holds the database in one long statement. It returns the
// rows deleted so far with any error.
func (s *SQLite) AuditPrune(ctx context.Context, before time.Time) (int, error) {
	cut, total := before.UTC(), 0
	for {
		ids, err := s.client.AuditLog.Query().Where(auditlog.TimeLT(cut)).
			Order(ent.Asc(auditlog.FieldID)).Limit(pruneBatch).IDs(ctx)
		if err != nil || len(ids) == 0 {
			return total, err
		}
		n, err := s.client.AuditLog.Delete().Where(auditlog.TimeLT(cut), auditlog.IDLTE(ids[len(ids)-1])).Exec(ctx)
		total += n
		if pruneBatchHook != nil {
			pruneBatchHook(n)
		}
		if err != nil || len(ids) < pruneBatch {
			return total, err
		}
	}
}

// TokenCreate creates a token from 256 random bits; only the SHA-256 of the
// plaintext is stored.
func (s *SQLite) TokenCreate(ctx context.Context) (string, string, error) {
	return s.TokenCreateScoped(ctx, "")
}

// TokenCreateScoped is TokenCreate for a token limited to scope.
func (s *SQLite) TokenCreateScoped(ctx context.Context, scope string) (string, string, error) {
	var raw [32]byte
	rand.Read(raw[:]) // never returns an error; crashes the program instead
	plain := base64.RawURLEncoding.EncodeToString(raw[:])
	id, err := newID()
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(plain))
	if err := s.client.Token.Create().SetID(id).SetHash(sum[:]).SetScope(scope).SetCreatedAt(time.Now().UTC()).Exec(ctx); err != nil {
		return "", "", err
	}
	return id, plain, nil
}

// TokenCheck compares the plaintext's SHA-256 with every stored hash in
// constant time.
func (s *SQLite) TokenCheck(ctx context.Context, plaintext string) (string, bool, error) {
	toks, err := s.client.Token.Query().All(ctx)
	if err != nil {
		return "", false, err
	}
	sum := sha256.Sum256([]byte(plaintext))
	found := ""
	for _, t := range toks {
		if subtle.ConstantTimeCompare(sum[:], t.Hash) == 1 {
			found = t.ID
		}
	}
	return found, found != "", nil
}

// TokenList lists the tokens oldest first, without their hashes.
func (s *SQLite) TokenList(ctx context.Context) ([]TokenInfo, error) {
	toks, err := s.client.Token.Query().Order(ent.Asc(token.FieldCreatedAt), ent.Asc(token.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TokenInfo, len(toks))
	for i, t := range toks {
		out[i] = TokenInfo{ID: t.ID, CreatedAt: t.CreatedAt, Scope: t.Scope}
	}
	return out, nil
}

// TokenScope returns a token's scope.
func (s *SQLite) TokenScope(ctx context.Context, id string) (string, error) {
	t, err := s.client.Token.Get(ctx, id)
	if ent.IsNotFound(err) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return t.Scope, nil
}

// TokenDelete deletes a token and its sessions in one transaction.
func (s *SQLite) TokenDelete(ctx context.Context, id string) error {
	return s.tx(ctx, func(tx *ent.Tx) error {
		if _, err := tx.Session.Delete().Where(session.TokenID(id)).Exec(ctx); err != nil {
			return err
		}
		err := tx.Token.DeleteOneID(id).Exec(ctx)
		if ent.IsNotFound(err) {
			return ErrNotFound
		}
		return err
	})
}

// SessionCreate opens a session for tokenID; only the SHA-256 of the
// returned cookie value is stored.
func (s *SQLite) SessionCreate(ctx context.Context, tokenID string, now time.Time) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	plain := base64.RawURLEncoding.EncodeToString(raw)
	idRaw := make([]byte, 16)
	if _, err := rand.Read(idRaw); err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(plain))
	err := s.client.Session.Create().SetID(hex.EncodeToString(idRaw)).SetHash(sum[:]).
		SetTokenID(tokenID).SetCreatedAt(now.UTC()).SetLastSeen(now.UTC()).Exec(ctx)
	if err != nil {
		return "", err
	}
	return plain, nil
}

// SessionCheck looks the session up by the SHA-256 of its cookie value (a
// hash of 256 random bits, so a lookup leaks nothing).
func (s *SQLite) SessionCheck(ctx context.Context, plaintext string, now time.Time, touch bool, idleFor, maxFor time.Duration) (string, time.Time, bool, error) {
	sum := sha256.Sum256([]byte(plaintext))
	row, err := s.client.Session.Query().Where(session.Hash(sum[:])).Only(ctx)
	if ent.IsNotFound(err) {
		return "", time.Time{}, false, nil
	}
	if err != nil {
		return "", time.Time{}, false, err
	}
	idle, abs := row.LastSeen.Add(idleFor), row.CreatedAt.Add(maxFor)
	if !now.Before(idle) || !now.Before(abs) {
		if err := s.client.Session.DeleteOneID(row.ID).Exec(ctx); err != nil && !ent.IsNotFound(err) {
			return "", time.Time{}, false, err
		}
		return "", time.Time{}, false, nil
	}
	if has, err := s.client.Token.Query().Where(token.ID(row.TokenID)).Exist(ctx); err != nil || !has {
		return "", time.Time{}, false, err
	}
	if touch {
		if err := s.client.Session.UpdateOneID(row.ID).SetLastSeen(now.UTC()).Exec(ctx); err != nil {
			return "", time.Time{}, false, err
		}
		idle = now.Add(idleFor)
	}
	return row.TokenID, earlier(idle, abs), true, nil
}

// earlier returns the earlier of a and b.
func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// SessionDelete deletes a session; none is not an error.
func (s *SQLite) SessionDelete(ctx context.Context, plaintext string) error {
	sum := sha256.Sum256([]byte(plaintext))
	_, err := s.client.Session.Delete().Where(session.Hash(sum[:])).Exec(ctx)
	return err
}

// SessionPrune deletes the idle and the over-age sessions.
func (s *SQLite) SessionPrune(ctx context.Context, idleBefore, createdBefore time.Time) (int, error) {
	return s.client.Session.Delete().Where(session.Or(
		session.LastSeenLTE(idleBefore.UTC()), session.CreatedAtLTE(createdBefore.UTC()))).Exec(ctx)
}

// tx runs fn in a transaction, rolling back on any error.
func (s *SQLite) tx(ctx context.Context, fn func(*ent.Tx) error) error {
	tx, err := s.client.Tx(ctx)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, rollback(tx))
	}
	return tx.Commit()
}

// rollback rolls tx back, ignoring an already-finished transaction.
func rollback(tx *ent.Tx) error {
	if err := tx.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return nil
}

// newID returns a new UUIDv7 string.
func newID() (string, error) {
	u, err := uuid.NewV7()
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// createRevision inserts rev with the given parent and cause, under rev.ID or,
// when that is empty, a new ID.
func createRevision(ctx context.Context, tx *ent.Tx, rev Revision, parent string, cause Cause) (*ent.Revision, error) {
	if rev.ModelVersion != model.ModelVersion {
		return nil, fmt.Errorf("%w: %d", ErrModelVersion, rev.ModelVersion)
	}
	id := rev.ID
	if id == "" {
		var err error
		if id, err = newID(); err != nil {
			return nil, err
		}
	}
	c := tx.Revision.Create().SetID(id).SetModel(string(rev.Model)).SetModelVersion(rev.ModelVersion).
		SetRenderedSha256(rev.RenderedSHA256).SetCreatedAt(time.Now().UTC()).
		SetCause(revision.Cause(cause)).SetSummary(rev.Summary)
	if parent != "" {
		c.SetParentID(parent)
	}
	return c.Save(ctx)
}

// currentDraft reads the draft row and checks its head is expectHead.
func currentDraft(ctx context.Context, c *ent.Client, expectHead string) (*ent.Draft, error) {
	d, err := c.Draft.Get(ctx, draftID)
	if ent.IsNotFound(err) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if d.HeadRevisionID != expectHead {
		return nil, ErrStale
	}
	return d, nil
}

// readDraft reads the draft row and its changes in sequence order.
func readDraft(ctx context.Context, c *ent.Client) (Draft, error) {
	d, err := c.Draft.Get(ctx, draftID)
	if ent.IsNotFound(err) {
		return Draft{}, ErrNotFound
	}
	if err != nil {
		return Draft{}, err
	}
	chs, err := c.DraftChange.Query().Order(ent.Asc(draftchange.FieldSeq)).All(ctx)
	if err != nil {
		return Draft{}, err
	}
	out := Draft{BaseID: d.BaseRevisionID, HeadID: d.HeadRevisionID, Changes: make([]Change, len(chs))}
	for i, ch := range chs {
		out.Changes[i] = Change{Seq: ch.Seq, Method: ch.Method, Path: ch.Path, Summary: ch.Summary,
			Result: ch.Result, RevisionID: ch.RevisionID, Renames: ch.Renames}
	}
	return out, nil
}

// fromEnt converts an ent revision to the store type.
func fromEnt(r *ent.Revision) Revision {
	return Revision{ID: r.ID, ParentID: r.ParentID, Model: []byte(r.Model), ModelVersion: r.ModelVersion,
		RenderedSHA256: r.RenderedSha256, CreatedAt: r.CreatedAt, Cause: Cause(r.Cause), Summary: r.Summary}
}

// DeploymentCreate stores d with a new UUIDv7.
func (s *SQLite) DeploymentCreate(ctx context.Context, d Deployment) (Deployment, error) {
	id, err := newID()
	if err != nil {
		return Deployment{}, err
	}
	d.ID = id
	return deploymentCreateTx(ctx, s.client, d)
}

// deploymentCreateTx inserts d under d.ID through c, a transaction's client or
// the store's.
func deploymentCreateTx(ctx context.Context, client *ent.Client, d Deployment) (Deployment, error) {
	c := client.Deployment.Create().SetID(d.ID).SetRevisionID(d.RevisionID).SetStatus(deployment.Status(d.Status)).
		SetRenderedSha256(d.RenderedSHA256).SetBackup(d.Backup).SetRecordOnly(d.RecordOnly).SetStarted(d.Started.UTC())
	if d.Problems != nil {
		c.SetProblems(d.Problems)
	}
	if !d.Finished.IsZero() {
		c.SetFinished(d.Finished.UTC())
	}
	r, err := c.Save(ctx)
	if err != nil {
		return Deployment{}, err
	}
	return deploymentFromEnt(r), nil
}

// DeploymentUpdate stores d's Status, Backup, Problems and Finished.
func (s *SQLite) DeploymentUpdate(ctx context.Context, d Deployment) error {
	return s.tx(ctx, func(tx *ent.Tx) error { return deploymentUpdateTx(ctx, tx, d) })
}

func deploymentUpdateTx(ctx context.Context, tx *ent.Tx, d Deployment) error {
	u := tx.Deployment.UpdateOneID(d.ID).SetStatus(deployment.Status(d.Status)).SetBackup(d.Backup)
	if d.Problems != nil {
		u.SetProblems(d.Problems)
	} else {
		u.ClearProblems()
	}
	if d.Finished.IsZero() {
		u.ClearFinished()
	} else {
		u.SetFinished(d.Finished.UTC())
	}
	err := u.Exec(ctx)
	if ent.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

// DeploymentGet returns one deployment.
func (s *SQLite) DeploymentGet(ctx context.Context, id string) (Deployment, error) {
	r, err := s.client.Deployment.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Deployment{}, ErrNotFound
	}
	if err != nil {
		return Deployment{}, err
	}
	return deploymentFromEnt(r), nil
}

// DeploymentList lists the deployments newest first.
func (s *SQLite) DeploymentList(ctx context.Context) ([]Deployment, error) {
	rs, err := s.client.Deployment.Query().Order(ent.Desc(deployment.FieldStarted), ent.Desc(deployment.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Deployment, len(rs))
	for i, r := range rs {
		out[i] = deploymentFromEnt(r)
	}
	return out, nil
}

// DeploymentPage lists one window of the deployments matching q, newest first,
// and counts all that match.
func (s *SQLite) DeploymentPage(ctx context.Context, q string, limit, offset int) ([]Deployment, int, error) {
	query := s.client.Deployment.Query()
	if q != "" {
		// status is an enum, which ent cannot search: match its values here
		var statuses []deployment.Status
		for _, st := range []DeploymentStatus{DeploymentRunning, DeploymentApplied, DeploymentFailed, DeploymentRestored, DeploymentRestoreFailed, DeploymentInterrupted} {
			if strings.Contains(string(st), strings.ToLower(q)) {
				statuses = append(statuses, deployment.Status(st))
			}
		}
		query.Where(deployment.Or(deployment.IDContainsFold(q), deployment.RevisionIDContainsFold(q),
			deployment.StatusIn(statuses...), deployment.BackupContainsFold(q)))
	}
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	query.Order(ent.Desc(deployment.FieldStarted), ent.Desc(deployment.FieldID)).Offset(offset)
	if limit > 0 {
		query.Limit(limit)
	}
	rs, err := query.All(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]Deployment, len(rs))
	for i, r := range rs {
		out[i] = deploymentFromEnt(r)
	}
	return out, total, nil
}

// DeploymentLatestApplied returns the newest (by Started, then ID) applied
// deployment that installed a file (not record-only); false when none.
func (s *SQLite) DeploymentLatestApplied(ctx context.Context) (Deployment, bool, error) {
	r, err := s.client.Deployment.Query().
		Where(deployment.StatusEQ(deployment.Status(DeploymentApplied)), deployment.RecordOnly(false)).
		Order(ent.Desc(deployment.FieldStarted), ent.Desc(deployment.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return Deployment{}, false, nil
	}
	if err != nil {
		return Deployment{}, false, err
	}
	return deploymentFromEnt(r), true, nil
}

// DeploymentDelete deletes one deployment that is not running.
func (s *SQLite) DeploymentDelete(ctx context.Context, id string) error {
	n, err := s.client.Deployment.Delete().
		Where(deployment.ID(id), deployment.StatusNEQ(deployment.Status(DeploymentRunning))).Exec(ctx)
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}

// deploymentFromEnt converts an ent deployment to the store type.
func deploymentFromEnt(r *ent.Deployment) Deployment {
	d := Deployment{ID: r.ID, RevisionID: r.RevisionID, Status: DeploymentStatus(r.Status), RenderedSHA256: r.RenderedSha256,
		Backup: r.Backup, RecordOnly: r.RecordOnly, Problems: r.Problems, Started: r.Started}
	if r.Finished != nil {
		d.Finished = *r.Finished
	}
	return d
}

// DraftOps returns the draft's stored operations in order.
func (s *SQLite) DraftOps(ctx context.Context) ([]Op, bool, error) {
	chs, err := s.client.DraftChange.Query().Order(ent.Asc(draftchange.FieldSeq)).All(ctx)
	if err != nil {
		return nil, false, err
	}
	var out []Op
	for _, ch := range chs {
		switch {
		case len(ch.Ops) > 0:
			for _, o := range ch.Ops {
				out = append(out, Op(o))
			}
		case ch.Body == nil:
			return nil, false, nil
		case *ch.Body == "":
			out = append(out, Op{Method: ch.Method, Path: ch.Path})
		default:
			out = append(out, Op{Method: ch.Method, Path: ch.Path, Body: json.RawMessage(*ch.Body)})
		}
	}
	return out, true, nil
}

// DriftRecord stores e and, with resolveBy, resolves the open events.
func (s *SQLite) DriftRecord(ctx context.Context, e DriftEvent, resolveBy string) (DriftEvent, error) {
	if e.ID == "" {
		id, err := newID()
		if err != nil {
			return DriftEvent{}, err
		}
		e.ID = "drift=" + id
	}
	if e.DetectedAt.IsZero() {
		e.DetectedAt = time.Now()
	}
	e.DetectedAt = e.DetectedAt.UTC()
	var rec DriftEvent
	err := s.tx(ctx, func(tx *ent.Tx) error {
		r, err := driftCreate(tx, e).Save(ctx)
		if err != nil {
			return err
		}
		rec = driftFromEnt(r)
		if resolveBy == "" {
			return nil
		}
		return tx.DriftEvent.Update().
			Where(driftevent.ResolvedAtIsNil(), driftevent.KindIn(driftevent.KindDrift, driftevent.KindUnparseable)).
			SetResolvedAt(time.Now().UTC()).SetResolvedBy(driftevent.ResolvedBy(resolveBy)).Exec(ctx)
	})
	if err != nil {
		return DriftEvent{}, err
	}
	return rec, nil
}

// driftCreate builds the insert of e.
func driftCreate(tx *ent.Tx, e DriftEvent) *ent.DriftEventCreate {
	c := tx.DriftEvent.Create().SetID(e.ID).SetDetectedAt(e.DetectedAt).SetKind(driftevent.Kind(e.Kind)).
		SetLiveSha256(e.LiveSHA256).SetInode(e.Inode).SetBaseRevision(e.BaseRevision).SetParseError(e.ParseError)
	if e.Diff != nil {
		c.SetDiff(e.Diff)
	}
	if len(e.Changed) > 0 {
		ch := make([]schema.DriftChange, len(e.Changed))
		for i, x := range e.Changed {
			ch[i] = schema.DriftChange(x)
		}
		c.SetChanged(ch)
	}
	if e.ResolvedAt != nil {
		c.SetResolvedAt(e.ResolvedAt.UTC())
	}
	if e.ResolvedBy != "" {
		c.SetResolvedBy(driftevent.ResolvedBy(e.ResolvedBy))
	}
	return c
}

// DriftCurrent returns the latest drift event.
func (s *SQLite) DriftCurrent(ctx context.Context) (DriftEvent, error) {
	r, err := s.client.DriftEvent.Query().
		Order(ent.Desc(driftevent.FieldDetectedAt), ent.Desc(driftevent.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return DriftEvent{}, ErrNotFound
	}
	if err != nil {
		return DriftEvent{}, err
	}
	return driftFromEnt(r), nil
}

// DriftPrune deletes the old drift events but never the current one, however
// old: it is the state of the live file.
func (s *SQLite) DriftPrune(ctx context.Context, before time.Time) (int, error) {
	n := 0
	err := s.tx(ctx, func(tx *ent.Tx) error {
		newest, err := tx.DriftEvent.Query().
			Order(ent.Desc(driftevent.FieldDetectedAt), ent.Desc(driftevent.FieldID)).FirstID(ctx)
		if ent.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		n, err = tx.DriftEvent.Delete().
			Where(driftevent.DetectedAtLT(before.UTC()), driftevent.IDNEQ(newest)).Exec(ctx)
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func driftFromEnt(r *ent.DriftEvent) DriftEvent {
	e := DriftEvent{ID: r.ID, DetectedAt: r.DetectedAt, Kind: DriftKind(r.Kind), LiveSHA256: r.LiveSha256,
		Inode: r.Inode, BaseRevision: r.BaseRevision, Diff: r.Diff, ParseError: r.ParseError, ResolvedAt: r.ResolvedAt}
	if r.ResolvedBy != nil {
		e.ResolvedBy = string(*r.ResolvedBy)
	}
	for _, c := range r.Changed {
		e.Changed = append(e.Changed, DriftChange(c))
	}
	return e
}
