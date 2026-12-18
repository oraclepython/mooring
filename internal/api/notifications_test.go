package api

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/store"
)

func TestNotificationsAPI(t *testing.T) {
	f, _, _ := lifecycleFx(t)
	ctx := context.Background()
	base := time.Now().Add(-time.Hour)
	var ids []string
	for i := 0; i < 5; i++ {
		n, err := f.srv.store.NotificationAdd(ctx, store.Notification{Type: "host-stale", Severity: "warning",
			Title: fmt.Sprintf("n%d", i), Entity: "e", Time: base.Add(time.Duration(i) * time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, n.ID)
	}
	get := func(q string, code int) map[string]any {
		return body(t, f.do("GET", "/v1/notifications"+q, f.authHdr(), ""), code)
	}
	m := get("?limit=2", 200)
	items := m["items"].([]any)
	if len(items) != 2 || m["unread"] != float64(5) || m["next"] == "" || items[0].(map[string]any)["id"] != ids[4] {
		t.Fatalf("%v", m)
	}
	if items[0].(map[string]any)["read_at"] != nil || items[0].(map[string]any)["title"] != "n4" {
		t.Fatalf("%v", items[0])
	}
	m2 := get("?limit=2&next="+m["next"].(string), 200)
	if got := itemIDs(m2); got[0] != ids[2] || got[1] != ids[1] {
		t.Fatalf("page 2 %v", got)
	}
	last := get("?limit=5", 200)
	if last["next"] != "" {
		t.Fatalf("next %v", last["next"])
	}
	for _, q := range []string{"?limit=0", "?limit=1001", "?limit=x"} {
		get(q, 400)
	}
	get("?next=garbage", 400)

	if w := f.do("POST", "/v1/notifications/"+ids[4]+"/read", f.authHdr(), ""); w.Code != 204 {
		t.Fatalf("read: %d %s", w.Code, w.Body)
	}
	u := get("?unread=1", 200)
	if u["unread"] != float64(4) || len(u["items"].([]any)) != 4 {
		t.Fatalf("%v", u)
	}
	if w := f.do("POST", "/v1/notifications/notification=nope/read", f.authHdr(), ""); w.Code != 404 {
		t.Fatalf("unknown: %d", w.Code)
	}
	w := f.do("POST", "/v1/notifications/read", f.authHdr(), "")
	if r := body(t, w, 200); r["marked"] != float64(4) {
		t.Fatalf("%v", r)
	}
	if u := get("?unread=1", 200); u["unread"] != float64(0) || len(u["items"].([]any)) != 0 {
		t.Fatalf("%v", u)
	}
}

func TestNotificationsPage(t *testing.T) {
	f, _, _ := lifecycleFx(t)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 3; i++ {
		if _, err := f.srv.store.NotificationAdd(context.Background(), store.Notification{Type: "host-stale", Severity: "warning", Title: "n", Entity: "e", Time: base.Add(time.Duration(i) * time.Minute)}); err != nil {
			t.Fatal(err)
		}
	}
	m := body(t, f.do("GET", "/v1/notifications?limit=1", f.authHdr(), ""), 200)
	pg := m["page"].(map[string]any)
	if len(m["items"].([]any)) != 1 || pg["total"] != float64(3) || pg["next"] != m["next"] || m["next"] == "" {
		t.Fatalf("%v", m)
	}
}

func TestNotificationsUnreadStrict(t *testing.T) {
	f, _, _ := lifecycleFx(t)
	if w := f.do("GET", "/v1/notifications?unread=yes", f.authHdr(), ""); w.Code != 400 || problemCode(t, w.Body.String()) != "invalid_value" {
		t.Fatalf("unread=yes: %d %s", w.Code, w.Body.String())
	}
	if w := f.do("GET", "/v1/notifications?unread=0", f.authHdr(), ""); w.Code != 200 {
		t.Fatalf("unread=0: %d %s", w.Code, w.Body.String())
	}
}
