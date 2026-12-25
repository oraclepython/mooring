package draft

import (
	"context"
	"errors"
	"testing"

	"github.com/oraclepython/mooring/internal/store"
)

// TestApplySave: a ChangeDesc with a Save stores through it, with the id and
// ETag made before the call.
func TestApplySave(t *testing.T) {
	ctx := t.Context()
	st := open(t)
	p, d := setup(t, st)
	tag := ETag(d.HeadID)

	boom := errors.New("boom")
	for _, tc := range []struct{ give, want error }{{boom, boom}, {store.ErrStale, ErrPrecondition}} {
		desc := ChangeDesc{Method: "PATCH", Path: "/v1/global", Save: func(context.Context, Write) (store.Draft, error) {
			return store.Draft{}, tc.give
		}}
		if _, err := p.Apply(ctx, tag, desc, setLease(700)); !errors.Is(err, tc.want) {
			t.Fatalf("Save error %v: Apply returned %v", tc.give, err)
		}
		if now, err := st.Draft(ctx); err != nil || now.HeadID != d.HeadID {
			t.Fatalf("head %+v, %v; want unchanged", now, err)
		}
		if len(p.snaps) > 2 {
			t.Fatalf("%d cached revisions after a failed save", len(p.snaps))
		}
		for id := range p.snaps {
			if id != d.HeadID && id != d.BaseID {
				t.Fatalf("revision %s cached after a failed save", id)
			}
		}
	}

	var got Write
	save := func(ctx context.Context, w Write) (store.Draft, error) {
		got = w
		if w.Change == nil {
			return st.Draft(ctx)
		}
		return st.Commit(ctx, w.ExpectHead, w.Revision, *w.Change)
	}
	res, err := p.Apply(ctx, tag, ChangeDesc{Method: "PATCH", Path: "/v1/global", Summary: "lease", Save: save}, setLease(700))
	if err != nil {
		t.Fatal(err)
	}
	if got.Change == nil || got.ExpectHead != d.HeadID || got.Revision.ID == "" || got.Revision.ID != res.Draft.HeadID ||
		got.Result.ETag != ETag(res.Draft.HeadID) || res.ETag != got.Result.ETag || got.Result.Draft.HeadID != d.HeadID {
		t.Fatalf("write %+v, result %+v", got, res)
	}
	if got.Before == nil || got.After == nil || got.Before == got.After || got.Before == p.snaps[res.Draft.HeadID].model {
		t.Fatalf("before %p after %p", got.Before, got.After)
	}
	if _, ok := p.snaps[res.Draft.HeadID]; !ok {
		t.Error("the new head is not cached")
	}

	got = Write{}
	same, err := p.Apply(ctx, res.ETag, ChangeDesc{Method: "PATCH", Path: "/v1/global", Save: save}, setLease(700))
	if err != nil {
		t.Fatal(err)
	}
	if got.Change != nil || got.Revision.ID != "" || got.ExpectHead != res.Draft.HeadID || got.Result.ETag != res.ETag ||
		!got.Result.NoChange || !same.NoChange || same.ETag != res.ETag || got.Before == nil {
		t.Fatalf("no change: write %+v, result %+v", got, same)
	}
}
