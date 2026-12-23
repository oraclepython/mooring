package api

import (
	"testing"
	"time"

	"github.com/oraclepython/mooring/internal/events"
)

// A draft write reaches the event stream as event `draft`.
func TestEventsStreamDeliversDraft(t *testing.T) {
	d := newDepFixture(t)
	d.srv.SetHub(events.NewHub())
	ts := eventsServer(t, d, time.Minute)
	_, sc, _ := openEvents(t, ts, d.authHdr())
	readUntil(t, sc, "retry: 3000")
	patchDomainTo(t, d, d.tag, "event.example")
	readUntil(t, sc, "event: draft")
}
