package store

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/dhcpevent"
	"github.com/oraclepython/mooring/internal/store/ent/eventcursor"
	"github.com/oraclepython/mooring/internal/store/ent/predicate"
)

const helperCursorID = "helper"

func fromDhcpEvent(r *ent.DhcpEvent) DhcpEvent {
	return DhcpEvent{ID: r.ID, Seq: r.Seq, Type: r.Type, Time: r.Time.UTC(), Source: r.Source,
		IP: r.IP, MAC: r.MAC, Name: r.Name, Line: r.Line, Detail: r.Detail, ReceivedAt: r.ReceivedAt.UTC()}
}

// DhcpEventRecord stores e unless its id exists. When e.Seq > 0 the cursor's
// after becomes e.Seq (its epoch is kept), in the same transaction.
func (s *SQLite) DhcpEventRecord(ctx context.Context, e DhcpEvent) (bool, error) {
	var stored bool
	err := s.tx(ctx, func(tx *ent.Tx) error {
		var cur *HelperCursor
		if e.Seq > 0 {
			old, err := tx.EventCursor.Get(ctx, helperCursorID)
			if err != nil && !ent.IsNotFound(err) {
				return err
			}
			epoch := ""
			if err == nil {
				epoch = old.Epoch
			}
			cur = &HelperCursor{Epoch: epoch, After: e.Seq}
		}
		var err error
		stored, err = recordTx(ctx, tx, e, cur)
		return err
	})
	if err != nil {
		return false, err
	}
	return stored, nil
}

// DhcpEventRecordAt stores e unless its id exists and, when cur is not nil,
// sets the cursor to *cur in the same transaction (also for a duplicate).
func (s *SQLite) DhcpEventRecordAt(ctx context.Context, e DhcpEvent, cur *HelperCursor) (bool, error) {
	var stored bool
	err := s.tx(ctx, func(tx *ent.Tx) error {
		var err error
		stored, err = recordTx(ctx, tx, e, cur)
		return err
	})
	if err != nil {
		return false, err
	}
	return stored, nil
}

func recordTx(ctx context.Context, tx *ent.Tx, e DhcpEvent, cur *HelperCursor) (bool, error) {
	if e.Seq > math.MaxInt64 {
		return false, fmt.Errorf("store: dhcp event %s: seq %d beyond int64", e.ID, e.Seq)
	}
	stored := false
	exists, err := tx.DhcpEvent.Query().Where(dhcpevent.ID(e.ID)).Exist(ctx)
	if err != nil {
		return false, err
	}
	if !exists {
		received := e.ReceivedAt
		if received.IsZero() {
			received = time.Now()
		}
		c := tx.DhcpEvent.Create().SetID(e.ID).SetSeq(e.Seq).SetType(e.Type).SetTime(e.Time.UTC()).
			SetSource(e.Source).SetIP(e.IP).SetMAC(e.MAC).SetName(e.Name).SetLine(e.Line).
			SetReceivedAt(received.UTC())
		if len(e.Detail) > 0 {
			c.SetDetail(e.Detail)
		}
		if _, err := c.Save(ctx); err != nil {
			return false, err
		}
		stored = true
	}
	if cur == nil {
		return stored, nil
	}
	return stored, setCursor(ctx, tx, *cur)
}

func setCursor(ctx context.Context, tx *ent.Tx, c HelperCursor) error {
	if c.After > math.MaxInt64 {
		return fmt.Errorf("store: helper cursor %d beyond int64", c.After)
	}
	now := time.Now().UTC()
	n, err := tx.EventCursor.Update().Where(eventcursor.ID(helperCursorID)).
		SetAfter(c.After).SetEpoch(c.Epoch).SetUpdatedAt(now).Save(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		_, err = tx.EventCursor.Create().SetID(helperCursorID).
			SetAfter(c.After).SetEpoch(c.Epoch).SetUpdatedAt(now).Save(ctx)
	}
	return err
}

// DhcpEventCursor returns the stored cursor's after, 0 when none.
func (s *SQLite) DhcpEventCursor(ctx context.Context) (uint64, error) {
	c, err := s.DhcpEventHelperCursor(ctx)
	return c.After, err
}

// DhcpEventHelperCursor returns the stored cursor; zero when none.
func (s *SQLite) DhcpEventHelperCursor(ctx context.Context) (HelperCursor, error) {
	c, err := s.client.EventCursor.Get(ctx, helperCursorID)
	if ent.IsNotFound(err) {
		return HelperCursor{}, nil
	}
	if err != nil {
		return HelperCursor{}, err
	}
	return HelperCursor{Epoch: c.Epoch, After: c.After}, nil
}

// DhcpEventCursorSet sets the cursor.
func (s *SQLite) DhcpEventCursorSet(ctx context.Context, c HelperCursor) error {
	return s.tx(ctx, func(tx *ent.Tx) error { return setCursor(ctx, tx, c) })
}

// dhcpEventPreds is the filter of q without its cursor.
func dhcpEventPreds(q DhcpEventQuery) []predicate.DhcpEvent {
	var ps []predicate.DhcpEvent
	if len(q.Types) > 0 {
		ps = append(ps, dhcpevent.TypeIn(q.Types...))
	}
	if q.IP != "" {
		ps = append(ps, dhcpevent.IP(q.IP))
	}
	if q.MAC != "" {
		ps = append(ps, dhcpevent.MAC(q.MAC))
	}
	if !q.Since.IsZero() {
		ps = append(ps, dhcpevent.TimeGTE(q.Since.UTC()))
	}
	if !q.Until.IsZero() {
		ps = append(ps, dhcpevent.TimeLT(q.Until.UTC()))
	}
	return ps
}

// DhcpEventsCount counts the rows the query matches, ignoring its cursor and limit.
func (s *SQLite) DhcpEventsCount(ctx context.Context, q DhcpEventQuery) (int, error) {
	return s.client.DhcpEvent.Query().Where(dhcpEventPreds(q)...).Count(ctx)
}

// DhcpEvents lists events newest first.
func (s *SQLite) DhcpEvents(ctx context.Context, q DhcpEventQuery) ([]DhcpEvent, error) {
	if q.Limit < 1 || q.Limit > 1000 {
		return nil, fmt.Errorf("store: event limit %d outside 1..1000", q.Limit)
	}
	ps := dhcpEventPreds(q)
	if !q.BeforeTime.IsZero() {
		bt := q.BeforeTime.UTC()
		ps = append(ps, dhcpevent.Or(dhcpevent.TimeLT(bt), dhcpevent.And(dhcpevent.TimeEQ(bt), dhcpevent.IDLT(q.BeforeID))))
	}
	rows, err := s.client.DhcpEvent.Query().Where(ps...).
		Order(ent.Desc(dhcpevent.FieldTime), ent.Desc(dhcpevent.FieldID)).Offset(q.Offset).Limit(q.Limit).All(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]DhcpEvent, len(rows))
	for i, r := range rows {
		out[i] = fromDhcpEvent(r)
	}
	return out, nil
}

// DhcpEventGet returns one event by id.
func (s *SQLite) DhcpEventGet(ctx context.Context, id string) (DhcpEvent, error) {
	r, err := s.client.DhcpEvent.Get(ctx, id)
	if ent.IsNotFound(err) {
		return DhcpEvent{}, ErrNotFound
	}
	if err != nil {
		return DhcpEvent{}, err
	}
	return fromDhcpEvent(r), nil
}

// DhcpEventDetailSet sets the detail of one event.
func (s *SQLite) DhcpEventDetailSet(ctx context.Context, id string, detail json.RawMessage) error {
	err := s.client.DhcpEvent.UpdateOneID(id).SetDetail(detail).Exec(ctx)
	if ent.IsNotFound(err) {
		return ErrNotFound
	}
	return err
}

// DhcpEventLatest returns the newest event of typ with time >= notBefore.
func (s *SQLite) DhcpEventLatest(ctx context.Context, typ string, notBefore time.Time) (DhcpEvent, bool, error) {
	ps := []predicate.DhcpEvent{dhcpevent.Type(typ)}
	if !notBefore.IsZero() {
		ps = append(ps, dhcpevent.TimeGTE(notBefore.UTC()))
	}
	r, err := s.client.DhcpEvent.Query().Where(ps...).
		Order(ent.Desc(dhcpevent.FieldTime), ent.Desc(dhcpevent.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return DhcpEvent{}, false, nil
	}
	if err != nil {
		return DhcpEvent{}, false, err
	}
	return fromDhcpEvent(r), true, nil
}

// DhcpEventBefore returns the event with the newest received_at strictly before receivedAt.
func (s *SQLite) DhcpEventBefore(ctx context.Context, receivedAt time.Time) (DhcpEvent, bool, error) {
	r, err := s.client.DhcpEvent.Query().Where(dhcpevent.ReceivedAtLT(receivedAt.UTC())).
		Order(ent.Desc(dhcpevent.FieldReceivedAt), ent.Desc(dhcpevent.FieldID)).First(ctx)
	if ent.IsNotFound(err) {
		return DhcpEvent{}, false, nil
	}
	if err != nil {
		return DhcpEvent{}, false, err
	}
	return fromDhcpEvent(r), true, nil
}

// DhcpEventsPrune deletes events with time before before, except the newest dhcpd-started (loaded_at needs it for the whole dhcpd run, leg 21).
func (s *SQLite) DhcpEventsPrune(ctx context.Context, before time.Time) (int, error) {
	var n int
	err := s.tx(ctx, func(tx *ent.Tx) error {
		del := tx.DhcpEvent.Delete()
		preds := []predicate.DhcpEvent{dhcpevent.TimeLT(before.UTC())}
		keep, err := tx.DhcpEvent.Query().Where(dhcpevent.Type("dhcpd-started")).
			Order(ent.Desc(dhcpevent.FieldTime), ent.Desc(dhcpevent.FieldID)).First(ctx)
		if err == nil {
			preds = append(preds, dhcpevent.IDNEQ(keep.ID))
		} else if !ent.IsNotFound(err) {
			return err
		}
		n, err = del.Where(preds...).Exec(ctx)
		return err
	})
	return n, err
}
