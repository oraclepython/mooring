package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"entgo.io/ent/dialect/sql"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/historyentry"
	"github.com/oraclepython/mooring/internal/store/ent/historygap"
	"github.com/oraclepython/mooring/internal/store/ent/predicate"
)

func fromHistoryEntry(r *ent.HistoryEntry) HistoryEntry {
	e := HistoryEntry{ID: r.ID, Time: r.Time.UTC(), DeploymentID: r.DeploymentID, RevisionID: r.RevisionID,
		Cause: r.Cause, By: r.By, Actor: r.Actor, Via: r.Via, Entity: r.Entity, Kind: r.Kind, Name: r.Name,
		IPs: r.Ips, MAC: r.MAC, Action: r.Action, Reason: r.Reason, Before: r.Before, After: r.After}
	if e.IPs == nil {
		e.IPs = []string{}
	}
	e.Changes = make([]HistoryChange, len(r.Changes))
	for i, c := range r.Changes {
		e.Changes[i] = HistoryChange{Path: c["path"], Kind: c["kind"], Before: c["before"], After: c["after"]}
	}
	return e
}

// historyContains matches rows where any of cols contains q, ignoring case;
// %, _ and \ in q are literal.
func historyContains(q string, cols ...string) predicate.HistoryEntry {
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(q))
	pat := "%" + esc + "%"
	return predicate.HistoryEntry(func(s *sql.Selector) {
		ps := make([]*sql.Predicate, len(cols))
		for i, c := range cols {
			col := s.C(c)
			ps[i] = sql.P(func(b *sql.Builder) {
				b.WriteString("lower(" + col + ") LIKE ").Arg(pat).WriteString(` ESCAPE '\'`)
			})
		}
		s.Where(sql.Or(ps...))
	})
}

// RecordHistory stores es in one transaction, all or nothing.
func (s *SQLite) RecordHistory(ctx context.Context, es []HistoryEntry) error {
	if len(es) == 0 {
		return nil
	}
	return s.tx(ctx, func(tx *ent.Tx) error { return recordHistoryTx(ctx, tx, es) })
}

func recordHistoryTx(ctx context.Context, tx *ent.Tx, es []HistoryEntry) error {
	for _, e := range es {
		ips := e.IPs
		if ips == nil {
			ips = []string{}
		}
		changes := make([]map[string]string, len(e.Changes))
		for i, c := range e.Changes {
			changes[i] = map[string]string{"path": c.Path, "kind": c.Kind, "before": c.Before, "after": c.After}
		}
		c := tx.HistoryEntry.Create().SetID(e.ID).SetTime(e.Time.UTC()).SetDeploymentID(e.DeploymentID).
			SetRevisionID(e.RevisionID).SetCause(e.Cause).SetBy(e.By).SetActor(e.Actor).SetVia(e.Via).
			SetEntity(e.Entity).SetKind(e.Kind).SetName(e.Name).SetIps(ips).SetMAC(e.MAC).
			SetAction(e.Action).SetChanges(changes).SetReason(e.Reason)
		if len(e.Before) > 0 {
			c.SetBefore(e.Before)
		}
		if len(e.After) > 0 {
			c.SetAfter(e.After)
		}
		if err := c.Exec(ctx); err != nil {
			return err
		}
	}
	return nil
}

// historyPreds is the filter of q without its cursor.
func historyPreds(q HistoryQuery) []predicate.HistoryEntry {
	var ps []predicate.HistoryEntry
	if q.Q != "" {
		// ips is JSON text: its punctuation must not match (B-151)
		fields := []string{historyentry.FieldName, historyentry.FieldMAC, historyentry.FieldIps}
		if strings.ContainsAny(q.Q, "\"[],") {
			fields = fields[:2]
		}
		ps = append(ps, historyContains(q.Q, fields...))
	}
	if q.Entity != "" {
		ps = append(ps, historyentry.Entity(q.Entity))
	}
	if q.By != "" {
		ps = append(ps, historyentry.By(q.By))
	}
	if q.Cause != "" {
		ps = append(ps, historyentry.Cause(q.Cause))
	}
	if q.DeploymentID != "" {
		ps = append(ps, historyentry.DeploymentID(q.DeploymentID))
	}
	if q.RevisionID != "" {
		ps = append(ps, historyentry.RevisionID(q.RevisionID))
	}
	if !q.Since.IsZero() {
		ps = append(ps, historyentry.TimeGTE(q.Since.UTC()))
	}
	if !q.Until.IsZero() {
		ps = append(ps, historyentry.TimeLT(q.Until.UTC()))
	}
	return ps
}

// HistoryCount counts the rows the query matches, ignoring its cursor and limit.
func (s *SQLite) HistoryCount(ctx context.Context, q HistoryQuery) (int, error) {
	return s.client.HistoryEntry.Query().Where(historyPreds(q)...).Count(ctx)
}

// ListHistory lists entries newest first.
func (s *SQLite) ListHistory(ctx context.Context, q HistoryQuery) ([]HistoryEntry, error) {
	if q.Limit < 1 || q.Limit > 1000 {
		return nil, fmt.Errorf("store: history limit %d outside 1..1000", q.Limit)
	}
	ps := historyPreds(q)
	if !q.BeforeTime.IsZero() {
		bt := q.BeforeTime.UTC()
		ps = append(ps, historyentry.Or(historyentry.TimeLT(bt), historyentry.And(historyentry.TimeEQ(bt), historyentry.IDLT(q.BeforeID))))
	}
	rows, err := s.client.HistoryEntry.Query().Where(ps...).
		Order(ent.Desc(historyentry.FieldTime), ent.Desc(historyentry.FieldID)).Offset(q.Offset).Limit(q.Limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HistoryEntry, len(rows))
	for i, r := range rows {
		out[i] = fromHistoryEntry(r)
	}
	return out, nil
}

// GetHistory returns one entry by id.
func (s *SQLite) GetHistory(ctx context.Context, id string) (HistoryEntry, error) {
	r, err := s.client.HistoryEntry.Get(ctx, id)
	if ent.IsNotFound(err) {
		return HistoryEntry{}, ErrNotFound
	}
	if err != nil {
		return HistoryEntry{}, err
	}
	return fromHistoryEntry(r), nil
}

// PruneHistory deletes entries with time before before, and the history gaps
// older than before (leg 21); it returns the number of entries.
func (s *SQLite) PruneHistory(ctx context.Context, before time.Time) (int, error) {
	var n int
	err := s.tx(ctx, func(tx *ent.Tx) error {
		var err error
		n, err = tx.HistoryEntry.Delete().Where(historyentry.TimeLT(before.UTC())).Exec(ctx)
		if err != nil {
			return err
		}
		_, err = tx.HistoryGap.Delete().Where(historygap.TimeLT(before.UTC())).Exec(ctx)
		return err
	})
	return n, err
}

// HistoryGapAdd stores g with a new id (and now as Time when zero) and returns it.
func (s *SQLite) HistoryGapAdd(ctx context.Context, g HistoryGap) (HistoryGap, error) {
	id, err := newID()
	if err != nil {
		return HistoryGap{}, err
	}
	g.ID = id
	if g.Time.IsZero() {
		g.Time = time.Now().UTC()
	} else {
		g.Time = g.Time.UTC()
	}
	if len(g.Detail) > 512 {
		g.Detail = strings.ToValidUTF8(g.Detail[:512], "")
	}
	err = s.client.HistoryGap.Create().SetID(g.ID).SetTime(g.Time).SetKind(g.Kind).
		SetDeploymentID(g.DeploymentID).SetRevisionID(g.RevisionID).SetDetail(g.Detail).Exec(ctx)
	return g, err
}

// HistoryGaps lists the newest limit gaps, newest first.
func (s *SQLite) HistoryGaps(ctx context.Context, limit int) ([]HistoryGap, error) {
	if limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("store: history gap limit %d outside 1..1000", limit)
	}
	rows, err := s.client.HistoryGap.Query().
		Order(ent.Desc(historygap.FieldTime), ent.Desc(historygap.FieldID)).Limit(limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HistoryGap, 0, len(rows))
	for _, r := range rows {
		out = append(out, HistoryGap{ID: r.ID, Time: r.Time.UTC(), Kind: r.Kind,
			DeploymentID: r.DeploymentID, RevisionID: r.RevisionID, Detail: r.Detail})
	}
	return out, nil
}

// HistoryGapExists reports whether a gap names deploymentID (when non-empty), else revisionID.
func (s *SQLite) HistoryGapExists(ctx context.Context, deploymentID, revisionID string) (bool, error) {
	q := s.client.HistoryGap.Query()
	switch {
	case deploymentID != "":
		q = q.Where(historygap.DeploymentID(deploymentID))
	case revisionID != "":
		q = q.Where(historygap.RevisionID(revisionID))
	default:
		return false, nil
	}
	return q.Exist(ctx)
}

// HistoryEmpty reports whether there are no history entries.
func (s *SQLite) HistoryEmpty(ctx context.Context) (bool, error) {
	ok, err := s.client.HistoryEntry.Query().Exist(ctx)
	return !ok, err
}

// LatestHistory returns each listed entity's newest entry; entities without history are absent.
func (s *SQLite) LatestHistory(ctx context.Context, entities []string) (map[string]HistoryEntry, error) {
	out := map[string]HistoryEntry{}
	for chunk := range slices.Chunk(entities, 500) {
		rows, err := s.client.HistoryEntry.Query().Where(historyentry.EntityIn(chunk...)).
			Select(historyentry.FieldID, historyentry.FieldEntity, historyentry.FieldTime,
				historyentry.FieldRevisionID, historyentry.FieldCause).
			Order(ent.Desc(historyentry.FieldTime), ent.Desc(historyentry.FieldID)).All(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if _, ok := out[r.Entity]; !ok {
				e := fromHistoryEntry(r)
				e.Changes = nil // not loaded
				out[r.Entity] = e
			}
		}
	}
	return out, nil
}
