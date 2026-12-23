package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"slices"
	"testing"
	"time"
)

func sessionSetup(t *testing.T) (*SQLite, string, string, time.Time) {
	t.Helper()
	s, _ := openTest(t)
	id, _, err := s.TokenCreate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	plain, err := s.SessionCreate(context.Background(), id, now)
	if err != nil {
		t.Fatal(err)
	}
	return s, id, plain, now
}

func TestSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	s, id, plain, now := sessionSetup(t)
	tid, exp, ok, err := s.SessionCheck(ctx, plain, now, false, DefaultSessionIdle, DefaultSessionMax)
	if err != nil || !ok || tid != id || !exp.Equal(now.Add(DefaultSessionIdle)) {
		t.Fatalf("check %q %v %v %v", tid, exp, ok, err)
	}
	if err := s.SessionDelete(ctx, plain); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now, false, DefaultSessionIdle, DefaultSessionMax); ok {
		t.Fatal("deleted session ok")
	}
	if err := s.SessionDelete(ctx, plain); err != nil {
		t.Fatalf("delete absent: %v", err)
	}
}

func TestSessionIdle(t *testing.T) {
	ctx := context.Background()
	s, _, plain, now := sessionSetup(t)
	t1 := now.Add(29 * time.Minute)
	t2 := t1.Add(29 * time.Minute)
	for _, at := range []time.Time{t1, t2} {
		if _, _, ok, err := s.SessionCheck(ctx, plain, at, true, DefaultSessionIdle, DefaultSessionMax); err != nil || !ok {
			t.Fatalf("at %v: %v %v", at, ok, err)
		}
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, t2.Add(31*time.Minute), true, DefaultSessionIdle, DefaultSessionMax); ok {
		t.Fatal("idle session ok")
	}
	n, err := s.client.Session.Query().Count(ctx)
	if err != nil || n != 0 {
		t.Fatalf("rows %d %v", n, err)
	}
}

func TestSessionAbsolute(t *testing.T) {
	ctx := context.Background()
	s, _, plain, now := sessionSetup(t)
	for at := now.Add(20 * time.Minute); at.Before(now.Add(DefaultSessionMax)); at = at.Add(20 * time.Minute) {
		if _, _, ok, err := s.SessionCheck(ctx, plain, at, true, DefaultSessionIdle, DefaultSessionMax); err != nil || !ok {
			t.Fatalf("at %v: %v %v", at, ok, err)
		}
	}
	_, exp, ok, _ := s.SessionCheck(ctx, plain, now.Add(DefaultSessionMax-time.Minute), true, DefaultSessionIdle, DefaultSessionMax)
	if !ok || !exp.Equal(now.Add(DefaultSessionMax)) {
		t.Fatalf("near the end: %v %v", ok, exp)
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now.Add(DefaultSessionMax+time.Second), true, DefaultSessionIdle, DefaultSessionMax); ok {
		t.Fatal("session past 12h ok")
	}
}

func TestSessionNoTouch(t *testing.T) {
	ctx := context.Background()
	s, _, plain, now := sessionSetup(t)
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now.Add(20*time.Minute), false, DefaultSessionIdle, DefaultSessionMax); !ok {
		t.Fatal("not ok at +20m")
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now.Add(31*time.Minute), false, DefaultSessionIdle, DefaultSessionMax); ok {
		t.Fatal("ok at +31m without touch")
	}
}

func TestSessionDiesWithToken(t *testing.T) {
	ctx := context.Background()
	s, id, plain, now := sessionSetup(t)
	if err := s.TokenDelete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now, false, DefaultSessionIdle, DefaultSessionMax); ok {
		t.Fatal("session survived its token")
	}
	n, _ := s.client.Session.Query().Count(ctx)
	if n != 0 {
		t.Fatalf("rows %d", n)
	}
}

func TestSessionHashOnly(t *testing.T) {
	s, _, plain, _ := sessionSetup(t)
	var h []byte
	if err := s.db.QueryRow(`SELECT hash FROM sessions`).Scan(&h); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(plain))
	if bytes.Equal(h, []byte(plain)) || !slices.Equal(h, sum[:]) {
		t.Fatal("stored hash is not sha256(plaintext)")
	}
}

func TestAuditVia(t *testing.T) {
	ctx := context.Background()
	s, _ := openTest(t)
	if err := s.Audit(ctx, AuditEntry{Method: "GET", Path: "/v1/x", Status: 200, Via: "session"}); err != nil {
		t.Fatal(err)
	}
	var via string
	if err := s.db.QueryRow(`SELECT via FROM audit_log`).Scan(&via); err != nil || via != "session" {
		t.Fatalf("via %q %v", via, err)
	}
}

// TestMigrate0007KeepsAuditRows: rows written before 0007 read back with
// an empty via.
func TestMigrate0007KeepsAuditRows(t *testing.T) {
	ctx := context.Background()
	dir := schemaDir(t, 6)
	db := openRaw(t, dir)
	if _, err := db.ExecContext(ctx, `INSERT INTO audit_log (id, time, token_id, method, path, status, live_sha256) VALUES (7, '2026-11-29T10:00:00Z', 't1', 'GET', '/v1/a', 200, 'bb')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v := schemaVersions(t, s); !slices.Contains(v, 7) {
		t.Fatalf("versions %v", v)
	}
	var got string
	if err := s.db.QueryRow(`SELECT id || '|' || token_id || '|' || via FROM audit_log`).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != "7|t1|" {
		t.Fatalf("row %q", got)
	}
}

func TestSessionShorterIdle(t *testing.T) {
	ctx := context.Background()
	s, _, plain, now := sessionSetup(t)
	if _, _, ok, err := s.SessionCheck(ctx, plain, now.Add(10*time.Minute), false, 5*time.Minute, 12*time.Hour); err != nil || ok {
		t.Fatalf("idle 5m after 10m: ok=%v err=%v", ok, err)
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now.Add(10*time.Minute), false, 30*time.Minute, 12*time.Hour); ok {
		t.Fatal("session survived its deletion")
	}
	s2, _, plain2, now2 := sessionSetup(t)
	at := now2.Add(10 * time.Minute)
	_, exp, ok, err := s2.SessionCheck(ctx, plain2, at, true, 30*time.Minute, 12*time.Hour)
	if err != nil || !ok || !exp.Equal(at.Add(30*time.Minute)) {
		t.Fatalf("idle 30m: ok=%v exp=%v err=%v", ok, exp, err)
	}
}

func TestSessionShorterMax(t *testing.T) {
	ctx := context.Background()
	s, _, plain, now := sessionSetup(t)
	for at := now.Add(20 * time.Minute); at.Before(now.Add(2 * time.Hour)); at = at.Add(20 * time.Minute) {
		if _, _, ok, err := s.SessionCheck(ctx, plain, at, true, 30*time.Minute, 12*time.Hour); err != nil || !ok {
			t.Fatalf("at %v: %v %v", at, ok, err)
		}
	}
	if _, _, ok, _ := s.SessionCheck(ctx, plain, now.Add(2*time.Hour), true, 30*time.Minute, time.Hour); ok {
		t.Fatal("session past max 1h ok")
	}
}

// TestSessionPrune: the complement of SessionCheck's rule goes (idle or over
// age, the exact limits included); a live session stays.
func TestSessionPrune(t *testing.T) {
	ctx := context.Background()
	s, id, live, now := sessionSetup(t)
	const idle, max, huge = 30 * time.Minute, 12 * time.Hour, 1000 * time.Hour
	open := func(created, seen time.Duration) string {
		plain, err := s.SessionCreate(ctx, id, now.Add(-created))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, ok, err := s.SessionCheck(ctx, plain, now.Add(-seen), true, huge, huge); err != nil || !ok {
			t.Fatal(ok, err)
		}
		return plain
	}
	gone := map[string]string{
		"idle":       open(time.Hour, time.Hour),
		"idle limit": open(idle, idle),
		"over age":   open(13*time.Hour, time.Minute),
		"age limit":  open(max, time.Minute),
	}
	n, err := s.SessionPrune(ctx, now.Add(-idle), now.Add(-max))
	if err != nil || n != len(gone) {
		t.Fatalf("pruned %d, %v, want %d", n, err, len(gone))
	}
	for name, plain := range gone {
		// huge limits: only a deleted row is refused
		if _, _, ok, _ := s.SessionCheck(ctx, plain, now, false, huge, huge); ok {
			t.Errorf("%s session kept", name)
		}
	}
	if _, _, ok, err := s.SessionCheck(ctx, live, now, false, idle, max); err != nil || !ok {
		t.Fatalf("live session: %v %v", ok, err)
	}
}
