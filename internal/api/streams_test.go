package api

import "testing"

func TestStreamSetEnd(t *testing.T) {
	var s streamSet
	a, ra := s.add("k")
	b, _ := s.add("k")
	c, rc := s.add("j")
	if s.count() != 3 {
		t.Fatalf("count %d", s.count())
	}
	s.end("k")
	for _, ch := range []<-chan struct{}{a, b} {
		select {
		case <-ch:
		default:
			t.Fatal("channel not closed")
		}
	}
	select {
	case <-c:
		t.Fatal("other key closed")
	default:
	}
	if s.count() != 1 {
		t.Fatalf("count %d", s.count())
	}
	ra()
	if s.count() != 1 {
		t.Fatalf("count %d", s.count())
	}
	rc()
	if s.count() != 0 {
		t.Fatalf("count %d", s.count())
	}
	s.end("none")
	if len(sessionKey("x")) != 64 || sessionKey("x") == sessionKey("y") {
		t.Fatal("sessionKey")
	}
}
