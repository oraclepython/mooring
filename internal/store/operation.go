package store

import (
	"context"
	"database/sql"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/operation"
)

// SQLTx is a transaction somebody else began and will end.
type SQLTx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// DB returns the database handle, for DBOS to keep its own tables in the
// same file. It is not for queries on Mooring's tables.
func (s *SQLite) DB() *sql.DB { return s.db }

// joinedDriver is an ent driver inside a transaction that ent neither
// commits nor rolls back.
type joinedDriver struct{ entsql.Conn }

func (d joinedDriver) Tx(context.Context) (dialect.Tx, error) { return dialect.NopTx(d), nil }

func (d joinedDriver) BeginTx(ctx context.Context, _ *sql.TxOptions) (dialect.Tx, error) {
	return d.Tx(ctx)
}

func (joinedDriver) Close() error    { return nil }
func (joinedDriver) Dialect() string { return dialect.SQLite }

// joinTx wraps the caller's transaction for the helpers that take an ent.Tx.
func joinTx(ctx context.Context, tx SQLTx) (*ent.Tx, error) {
	return ent.NewClient(ent.Driver(joinedDriver{entsql.Conn{ExecQuerier: tx}})).Tx(ctx)
}

// CommitOperation implements Store.
func (s *SQLite) CommitOperation(ctx context.Context, keyCut time.Time, expectHead string, rev Revision, ch *Change, op Operation) (Draft, error) {
	var out Draft
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		out, err = s.commitOperationTx(ctx, tx, keyCut, expectHead, rev, ch, op)
		return err
	})
	if err != nil {
		return Draft{}, err
	}
	if ch != nil {
		s.AnnounceDraft()
	}
	return out, nil
}

// CommitOperationIn is CommitOperation in the caller's transaction, which it
// neither commits nor rolls back: on an error the caller must roll back. It
// does not call the OnDraftChange hook; the caller calls AnnounceDraft after
// its commit.
func (s *SQLite) CommitOperationIn(ctx context.Context, tx SQLTx, keyCut time.Time, expectHead string, rev Revision, ch *Change, op Operation) (Draft, error) {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return Draft{}, err
	}
	return s.commitOperationTx(ctx, etx, keyCut, expectHead, rev, ch, op)
}

// CancelOperationIn writes op as cancelled, without its key and result, in
// the caller's transaction.
func (s *SQLite) CancelOperationIn(ctx context.Context, tx SQLTx, op Operation) error {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return err
	}
	op.Status, op.Key, op.Result = OperationCancelled, "", nil
	return operationAddTx(ctx, etx, op)
}

func (s *SQLite) commitOperationTx(ctx context.Context, tx *ent.Tx, keyCut time.Time, expectHead string, rev Revision, ch *Change, op Operation) (out Draft, err error) {
	if ch != nil {
		out, err = s.commitTx(ctx, tx, expectHead, rev, *ch)
	} else if _, err = currentDraft(ctx, tx.Client(), expectHead); err == nil {
		out, err = readDraft(ctx, tx.Client())
	}
	if err != nil {
		return Draft{}, err
	}
	if op.Key != "" {
		// An expired key is taken off its old row, so it can be used again.
		if err := tx.Operation.Update().
			Where(operation.IdemKey(op.Key), operation.CreatedAtLT(keyCut.UTC())).
			ClearIdemKey().Exec(ctx); err != nil {
			return Draft{}, err
		}
	}
	if err := operationAddTx(ctx, tx, op); err != nil {
		return Draft{}, err
	}
	return out, nil
}

// operationAddTx inserts op; ErrOperationKey when its key is taken.
func operationAddTx(ctx context.Context, tx *ent.Tx, op Operation) error {
	c := tx.Operation.Create().SetID(op.ID).SetKind(op.Kind).SetStatus(op.Status).
		SetBodySha256(op.BodySHA256).SetEtag(op.ETag).SetCreatedAt(op.CreatedAt.UTC())
	if op.Key != "" {
		c.SetIdemKey(op.Key)
	}
	if op.Result != nil {
		c.SetResult(op.Result)
	}
	c.SetSubject(op.Subject)
	switch {
	case op.Status == OperationNeedsAttention: // still open
	case op.FinishedAt != nil:
		c.SetFinishedAt(op.FinishedAt.UTC())
	case op.Status == OperationDone || op.Status == OperationCancelled || op.Status == OperationFailed:
		c.SetFinishedAt(op.CreatedAt.UTC())
	}
	err := c.Exec(ctx)
	if op.Key != "" && ent.IsConstraintError(err) {
		return ErrOperationKey
	}
	return err
}

// OperationByKey implements Store.
func (s *SQLite) OperationByKey(ctx context.Context, key string, since time.Time) (Operation, error) {
	if key == "" {
		return Operation{}, ErrNotFound
	}
	r, err := s.client.Operation.Query().
		Where(operation.IdemKey(key), operation.CreatedAtGTE(since.UTC())).Only(ctx)
	if ent.IsNotFound(err) {
		return Operation{}, ErrNotFound
	}
	if err != nil {
		return Operation{}, err
	}
	return fromOperation(r), nil
}

func fromOperation(r *ent.Operation) Operation {
	o := Operation{ID: r.ID, Kind: r.Kind, Status: r.Status, BodySHA256: r.BodySha256,
		ETag: r.Etag, Result: r.Result, CreatedAt: r.CreatedAt, Subject: r.Subject}
	if r.IdemKey != nil {
		o.Key = *r.IdemKey
	}
	if r.FinishedAt != nil {
		o.FinishedAt = new(r.FinishedAt.UTC())
	}
	return o
}

// OperationGet implements Store.
func (s *SQLite) OperationGet(ctx context.Context, id string) (Operation, error) {
	return getOperation(ctx, s.client.Operation, id)
}

// OperationGetIn is OperationGet in the caller's transaction.
func (s *SQLite) OperationGetIn(ctx context.Context, tx SQLTx, id string) (Operation, error) {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return Operation{}, err
	}
	return getOperation(ctx, etx.Operation, id)
}

func getOperation(ctx context.Context, c *ent.OperationClient, id string) (Operation, error) {
	r, err := c.Get(ctx, id)
	if ent.IsNotFound(err) {
		return Operation{}, ErrNotFound
	}
	if err != nil {
		return Operation{}, err
	}
	return fromOperation(r), nil
}

// OperationsRunning implements Store.
func (s *SQLite) OperationsRunning(ctx context.Context, kind string) ([]Operation, error) {
	rows, err := s.client.Operation.Query().
		Where(operation.Kind(kind), operation.Status(OperationRunning)).
		Order(ent.Asc(operation.FieldCreatedAt), ent.Asc(operation.FieldID)).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Operation, len(rows))
	for i, r := range rows {
		out[i] = fromOperation(r)
	}
	return out, nil
}

// OperationUpdate implements Store.
func (s *SQLite) OperationUpdate(ctx context.Context, u OperationUpdate) (bool, error) {
	var done bool
	err := s.tx(ctx, func(tx *ent.Tx) (err error) {
		done, err = operationUpdateTx(ctx, tx, u)
		return err
	})
	if err != nil {
		return false, err
	}
	return done, nil
}

// OperationUpdateIn applies u in the caller's transaction and reports whether
// it did: false, and nothing written, when the operation is missing or in
// another status.
func (s *SQLite) OperationUpdateIn(ctx context.Context, tx SQLTx, u OperationUpdate) (bool, error) {
	etx, err := joinTx(ctx, tx)
	if err != nil {
		return false, err
	}
	return operationUpdateTx(ctx, etx, u)
}

func operationUpdateTx(ctx context.Context, tx *ent.Tx, u OperationUpdate) (bool, error) {
	c := tx.Operation.Update().
		Where(operation.ID(u.ID), operation.StatusIn(u.From...)).SetStatus(u.Status)
	if u.Result != nil {
		c.SetResult(u.Result)
	} else {
		c.ClearResult()
	}
	if u.FinishedAt != nil {
		c.SetFinishedAt(u.FinishedAt.UTC())
	} else {
		c.ClearFinishedAt()
	}
	n, err := c.Save(ctx)
	return n > 0, err
}

// OperationPage implements Store.
func (s *SQLite) OperationPage(ctx context.Context, q OperationQuery) ([]Operation, int, error) {
	query := s.client.Operation.Query()
	if q.Kind != "" {
		query.Where(operation.Kind(q.Kind))
	}
	if q.Status != "" {
		query.Where(operation.Status(q.Status))
	}
	total, err := query.Clone().Count(ctx)
	if err != nil {
		return nil, 0, err
	}
	query.Order(ent.Desc(operation.FieldCreatedAt), ent.Desc(operation.FieldID)).Offset(q.Offset)
	if q.Limit > 0 {
		query.Limit(q.Limit)
	}
	rows, err := query.All(ctx)
	if err != nil {
		return nil, 0, err
	}
	out := make([]Operation, len(rows))
	for i, r := range rows {
		out[i] = fromOperation(r)
	}
	return out, total, nil
}

// OperationPrune implements Store. It never deletes a row that is running or
// needs attention.
func (s *SQLite) OperationPrune(ctx context.Context, before time.Time) (int, error) {
	return s.client.Operation.Delete().
		Where(operation.CreatedAtLT(before.UTC()),
			operation.StatusNotIn(OperationRunning, OperationNeedsAttention)).Exec(ctx)
}
