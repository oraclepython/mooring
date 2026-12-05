package draft

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/store"
)

const mergeBase = `subnet 192.168.40.0 netmask 255.255.255.0 { pool { range 192.168.40.151 192.168.40.253; } }
subnet 192.168.50.0 netmask 255.255.255.0 { option routers 192.168.50.1; }
`

type mergeEnv struct {
	p              *Pipeline
	d              store.Draft
	pool, subnet50 string
}

func newMergeEnv(t *testing.T, src string) *mergeEnv {
	t.Helper()
	p, d := setupFrom(t, open(t), src)
	m, _, err := p.Revision(context.Background(), d.BaseID)
	if err != nil {
		t.Fatal(err)
	}
	e := &mergeEnv{p: p, d: d}
	for _, b := range m.Global.Body {
		if s, ok := b.(*model.Subnet); ok {
			if s.Network.String() == "192.168.50.0" {
				e.subnet50 = s.ID
			}
			for _, it := range s.Body {
				if pl, ok := it.(*model.Pool); ok {
					e.pool = pl.ID
				}
			}
		}
	}
	return e
}

func (e *mergeEnv) merge(t *testing.T, live string, changed []store.DriftChange, steps MergeSteps) (MergeResult, error) {
	t.Helper()
	return e.p.TrialMerge(context.Background(), []byte(live), changed, steps)
}

// movePool is a step that moves the pool's range to low-high.
func (e *mergeEnv) movePool(low, high string) MergeStep {
	return MergeStep{Entity: e.pool, Edit: func(m *model.Model) error {
		it, _, ok := model.FindByID(m, e.pool)
		if !ok {
			return fmt.Errorf("pool %s not found", e.pool)
		}
		pl := it.(*model.Pool)
		for _, pi := range pl.Body {
			if r, ok := pi.(*model.Range); ok {
				nm, _, err := model.FromFile("subnet 192.168.40.0 netmask 255.255.255.0 { pool { range " + low + " " + high + "; } }")
				if err != nil {
					return err
				}
				nr := nm.Global.Body[0].(*model.Subnet).Body[0].(*model.Pool).Body[0].(*model.Range)
				r.Low, r.High = nr.Low, nr.High
				return nil
			}
		}
		return errors.New("no range")
	}}
}

func only(batch ...MergeStep) MergeSteps {
	return func() ([]MergeStep, []MergeStep, error) { return nil, batch, nil }
}

func TestTrialMergeNoOverlapOtherSubnet(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	live := strings.Replace(mergeBase, "192.168.50.1;", "192.168.50.254;", 1)
	res, err := e.merge(t, live, []store.DriftChange{{EntityID: e.subnet50, Field: "x"}},
		only(e.movePool("192.168.40.100", "192.168.40.200")))
	if err != nil || len(res.Overlaps) != 0 {
		t.Fatalf("overlaps %+v, %v", res.Overlaps, err)
	}
}

func TestTrialMergeDirectOverlap(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	live := strings.Replace(mergeBase, "192.168.40.253", "192.168.40.250", 1)
	res, err := e.merge(t, live, []store.DriftChange{{EntityID: e.pool, Field: "range"}},
		only(e.movePool("192.168.40.100", "192.168.40.200")))
	if err != nil || len(res.Overlaps) != 1 {
		t.Fatalf("overlaps %+v, %v", res.Overlaps, err)
	}
	o := res.Overlaps[0]
	if !o.Batch || o.Index != 0 || !strings.HasPrefix(o.Reason, "targets ") {
		t.Fatalf("overlap %+v", o)
	}
}

func newHostStep(t *testing.T, id string) MergeStep {
	return MergeStep{Entity: id, Edit: func(m *model.Model) error {
		hm, _, err := model.FromFile("host n { hardware ethernet 00:00:00:00:00:09; fixed-address 192.168.40.200; }")
		if err != nil {
			return err
		}
		h := hm.Global.Body[0].(*model.Host)
		h.ID = id
		m.Global.Body = append(m.Global.Body, h)
		return nil
	}}
}

func TestTrialMergeSemanticOverlap(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	live := mergeBase + "host z { hardware ethernet 00:00:00:00:00:0a; fixed-address 192.168.40.200; }\n"
	id := model.NewID(model.KindHost)
	res, err := e.merge(t, live, []store.DriftChange{{EntityID: "host=other", Field: "x"}},
		only(newHostStep(t, id)))
	if err != nil || len(res.Overlaps) != 1 {
		t.Fatalf("overlaps %+v, %v", res.Overlaps, err)
	}
	o := res.Overlaps[0]
	if !o.Batch || o.Index != 0 || !strings.HasPrefix(o.Reason, "S-dup-fixed-address on ") {
		t.Fatalf("overlap %+v", o)
	}
}

const mergePre = mergeBase +
	"host a { hardware ethernet 00:00:00:00:00:01; fixed-address 192.168.40.11; }\n" +
	"host b { hardware ethernet 00:00:00:00:00:01; fixed-address 192.168.40.12; }\n"

func TestTrialMergePreexistingNotOverlap(t *testing.T) {
	e := newMergeEnv(t, mergePre)
	live := strings.Replace(mergePre, "192.168.50.1;", "192.168.50.254;", 1)
	res, err := e.merge(t, live, []store.DriftChange{{EntityID: e.subnet50, Field: "x"}},
		only(e.movePool("192.168.40.100", "192.168.40.200")))
	if err != nil || len(res.Overlaps) != 0 {
		t.Fatalf("overlaps %+v, %v", res.Overlaps, err)
	}
}

func TestTrialMergeLiveOnlyFindingNotOverlap(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	live := mergeBase +
		"host p { hardware ethernet 00:00:00:00:00:0b; fixed-address 192.168.40.60; }\n" +
		"host q { hardware ethernet 00:00:00:00:00:0c; fixed-address 192.168.40.60; }\n"
	res, err := e.merge(t, live, []store.DriftChange{{EntityID: "host=p", Field: "x"}},
		only(e.movePool("192.168.40.100", "192.168.40.200")))
	if err != nil || len(res.Overlaps) != 0 {
		t.Fatalf("overlaps %+v, %v", res.Overlaps, err)
	}
}

func TestTrialMergeReplayRefused(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	live := strings.Replace(mergeBase, "pool { range 192.168.40.151 192.168.40.253; }", "", 1)
	steps := func() ([]MergeStep, []MergeStep, error) {
		return []MergeStep{e.movePool("192.168.40.100", "192.168.40.200")}, nil, nil
	}
	res, err := e.merge(t, live, nil, steps)
	if err != nil || len(res.Overlaps) != 1 {
		t.Fatalf("overlaps %+v, %v", res.Overlaps, err)
	}
	o := res.Overlaps[0]
	if o.Batch || o.Index != 0 || !strings.HasPrefix(o.Reason, "refused on the live file: ") {
		t.Fatalf("overlap %+v", o)
	}
}

func TestTrialMergeUnparseable(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	_, err := e.merge(t, strings.Replace(mergeBase, "192.168.50.1;", "192.168.50.1", 1), nil, only())
	if !errors.Is(err, ErrLiveUnparseable) {
		t.Fatalf("err = %v", err)
	}
}

func TestTrialMergeStepsCalledFresh(t *testing.T) {
	e := newMergeEnv(t, mergeBase)
	calls := 0
	steps := func() ([]MergeStep, []MergeStep, error) {
		calls++
		return nil, []MergeStep{e.movePool("192.168.40.100", "192.168.40.200")}, nil
	}
	before, _ := e.p.Store.Draft(context.Background())
	if _, err := e.merge(t, mergeBase, nil, steps); err != nil {
		t.Fatal(err)
	}
	after, _ := e.p.Store.Draft(context.Background())
	if calls < 2 || before.HeadID != after.HeadID || before.BaseID != after.BaseID {
		t.Fatalf("calls %d, draft %+v -> %+v", calls, before, after)
	}
}
