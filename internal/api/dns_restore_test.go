package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/conf/model"
	"github.com/oraclepython/mooring/internal/draft"
	"github.com/oraclepython/mooring/internal/store"
)

const noneReason = "DNS records not restored: the applied configuration has none for this host"

// seenAgainThen is h1 stale and seen again while the server is down, then the
// applied model is edited before the server is back.
func seenAgainThen(t *testing.T, edit func(f *dnsOpFx) string) *dnsOpFx {
	t.Helper()
	f := newDNSOpFx(t, true)
	f.unreachable(t)
	f.goStale(t)
	f.failedAll(t)
	f.seen(t, f.h1, h1MAC)
	f.failedAll(t)
	m, _, err := model.FromFileNoSemantic(edit(f))
	if err != nil {
		t.Fatal(err)
	}
	f.applied.Store(m)
	f.serverBack()
	f.closed(t)
	return f
}

func wantNotRestored(t *testing.T, f *dnsOpFx) {
	t.Helper()
	wantReasons(t, f.st, f.h1, staleReason, restoringReason, noneReason)
	if ns := notes(t, f.st, "host-dns-left"); len(ns) != 0 {
		t.Fatalf("notes %+v", ns)
	}
}

const restoreSubnet = "subnet 10.0.0.0 netmask 255.255.0.0 { ddns-domainname \"wired.example\"; "

func TestDNSOpRestoreHostDeleted(t *testing.T) {
	f := seenAgainThen(t, func(*dnsOpFx) string {
		return dnsWireHead + restoreSubnet + "range 10.0.2.10 10.0.2.20; }\n"
	})
	wantNotRestored(t, f)
}

func TestDNSOpRestoreZonesGone(t *testing.T) {
	// The ids come from the names and places, so h1 stays the same host.
	f := seenAgainThen(t, func(*dnsOpFx) string {
		return "ddns-update-style standard;\nupdate-static-leases on;\n" + restoreSubnet +
			"host h1 { hardware ethernet " + h1MAC + "; ddns-hostname \"h1\"; fixed-address 10.0.1.5; } " +
			"range 10.0.2.10 10.0.2.20; }\n"
	})
	wantNotRestored(t, f)
}

// restoreOp is h1 stale and seen again, with operations nothing follows and
// no DNS worker: the restore is the running operation.
func restoreOp(t *testing.T) (*leaseFx, *store.SQLite, string, string) {
	t.Helper()
	f, e, _, h1, _ := engineFx(t)
	st := sqliteOf(f.fixture)
	f.srv.SetTransitions(sqlTransitions{st}, st)
	seedLC(t, f, h1, 20*day)
	e.pass(t.Context())
	if _, err := st.HostSeen(t.Context(), h1, time.Now(), h1MAC); err != nil {
		t.Fatal(err)
	}
	e.pass(t.Context())
	return f, st, h1, runningID(t, st)
}

func runningID(t *testing.T, st *store.SQLite) string {
	t.Helper()
	ops, err := st.OperationsRunning(t.Context(), store.OperationDNSRecords)
	if err != nil || len(ops) != 1 {
		t.Fatalf("operations %+v, %v", ops, err)
	}
	return ops[0].ID
}

func seedFinding(t *testing.T, st *store.SQLite, host, kind, zone, name, typ, value string) {
	t.Helper()
	if _, err := st.DNSFindingUpsert(t.Context(), store.DNSFinding{Zone: zone, Name: name, Type: typ, Value: value,
		Kind: kind, HostID: host, FirstSeen: time.Now(), LastSeen: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

func closeNow(t *testing.T, srv *Server, st *store.SQLite, id string) {
	t.Helper()
	inTx(t, st, true, func(tx store.SQLTx) error { return srv.DNSRecordsClose(t.Context(), tx, id) })
}

func lastReason(t *testing.T, st store.Store, host string) string {
	t.Helper()
	rs := reasons(t, st, host)
	return rs[len(rs)-1]
}

// TestDNSRecordsRestoreOldName: a refused removal of an old record is not a
// missing one.
func TestDNSRecordsRestoreOldName(t *testing.T) {
	f, st, h1, id := restoreOp(t)
	seedFinding(t, st, h1, "update_refused", "wired.example.", "old.wired.example.", "A", "10.0.1.5")
	seedFinding(t, st, h1, "changed_meanwhile", "0.10.in-addr.arpa.", "5.1.0.10.in-addr.arpa.", "PTR", "old.wired.example.")
	closeNow(t, f.srv, st, id)
	if got := lastReason(t, st, h1); got != "DNS records restored" {
		t.Fatalf("reason %q", got)
	}
	if ns := notes(t, st, "host-dns-left"); len(ns) != 0 {
		t.Fatalf("notes %+v", ns)
	}
}

// TestDNSRecordsUntrackedTitle: the title of an untracked host does not say
// it is active again.
func TestDNSRecordsUntrackedTitle(t *testing.T) {
	f, st, h1, _ := unfollowed(t)
	ws, err := st.WatchList(t.Context(), store.WatchQuery{TargetKind: "host", Target: h1})
	if err != nil || len(ws) != 1 {
		t.Fatalf("watches %+v, %v", ws, err)
	}
	if w := f.do("DELETE", "/v1/watches/"+ws[0].ID, f.authHdr(), ""); w.Code != 204 {
		t.Fatalf("delete %d", w.Code)
	}
	f.srv.NewLifecycleEngine().pass(t.Context())
	id := runningID(t, st)
	seedFinding(t, st, h1, "would_write", "wired.example.", "h1.wired.example.", "A", "10.0.1.5")
	closeNow(t, f.srv, st, id)
	ns := notes(t, st, "host-dns-left")
	if len(ns) != 1 || ns[0].Title != "h1: 1 of its DNS records is missing" {
		t.Fatalf("notes %+v", ns)
	}
}

// TestDNSRecordsOutcomeAddresses: the outcome entry is found by the host's
// address and MAC, as the entries of the marks are.
func TestDNSRecordsOutcomeAddresses(t *testing.T) {
	for outcome, fx := range map[string]func(*testing.T) (*leaseFx, *store.SQLite, string, string){
		"DNS records removed":  unfollowed,
		"DNS records restored": restoreOp,
	} {
		t.Run(outcome, func(t *testing.T) {
			f, st, h1, id := fx(t)
			closeNow(t, f.srv, st, id)
			all := reasons(t, st, h1)
			for _, q := range []string{"10.0.1.5", h1MAC} {
				es, err := st.ListHistory(t.Context(), store.HistoryQuery{Entity: h1, Cause: "lifecycle", Q: q, Limit: 100})
				if err != nil {
					t.Fatal(err)
				}
				if len(es) != len(all) || !slices.ContainsFunc(es, func(e store.HistoryEntry) bool {
					return e.Reason == outcome && slices.Equal(e.IPs, []string{"10.0.1.5"}) && e.MAC == h1MAC
				}) {
					t.Errorf("found by %s: %d of %q", q, len(es), all)
				}
			}
		})
	}
}

// TestDNSRecordsCloseOnFileStore: the applied config is read while the close
// holds the write lock and a draft write holds the pipeline, and the close
// does not wait for either.
func TestDNSRecordsCloseOnFileStore(t *testing.T) {
	st, err := store.Open(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := dnsOpModel(t, false)
	b, err := m.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	rev, err := st.Import(t.Context(), store.Revision{Model: b, ModelVersion: model.ModelVersion,
		RenderedSHA256: hex.EncodeToString(sum[:]), Summary: "import"})
	if err != nil {
		t.Fatal(err)
	}
	pipe := &draft.Pipeline{Store: st}
	srv := NewServer(Config{}, st, pipe, slog.New(slog.NewJSONHandler(&bytes.Buffer{}, nil)))
	srv.SetTransitions(sqlTransitions{st}, st)
	h1 := resv(t, m, "h1").ID
	const id = "0199d000-0000-7000-8000-000000000001"
	if err := (sqlTransitions{st}).Begin("", id, func(ctx context.Context, tx store.SQLTx) error {
		_, err := st.HostTransitionIn(ctx, tx, store.HostTransition{HostID: h1, Since: time.Now(), StaleAt: new(time.Now())},
			store.Operation{ID: id, Subject: h1, CreatedAt: time.Now(), Result: []byte(`{"action":"restore","host":"h1","jobs":null}`)})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	seedFinding(t, st, h1, "update_refused", "wired.example.", "old.wired.example.", "A", "10.0.1.5")
	seedFinding(t, st, h1, "update_refused", "wired.example.", "h1.wired.example.", "A", "10.0.1.5")

	held, release, written := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(written)
		_, _ = pipe.Apply(context.Background(), `"`+rev.ID+`"`, draft.ChangeDesc{}, func(*model.Model) error {
			close(held)
			<-release
			return context.Canceled // nothing to write
		})
	}()
	defer func() { close(release); <-written }()
	select {
	case <-held:
	case <-time.After(5 * time.Second):
		t.Fatal("the draft write does not hold the pipeline")
	}
	start, closed := time.Now(), make(chan struct{})
	go func() {
		defer close(closed)
		closeNow(t, srv, st, id)
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the close waits for the pipeline")
	}
	if d := time.Since(start); d > 500*time.Millisecond {
		t.Fatalf("the close took %v", d)
	}
	if got := lastReason(t, st, h1); got != "DNS records not all restored, 1 missing: A h1.wired.example. → 10.0.1.5" {
		t.Fatalf("reason %q", got)
	}
}
