package api

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
)

// streamSet holds the end channels of the open event streams by session
// key, so a logout ends its session's streams at once (leg 19). The zero
// value is ready to use.
type streamSet struct {
	mu sync.Mutex
	m  map[string]map[chan struct{}]struct{}
}

// add registers a stream under key; the channel is closed by end(key).
// remove must be called when the stream returns (safe after end).
func (s *streamSet) add(key string) (ended <-chan struct{}, remove func()) {
	ch := make(chan struct{})
	s.mu.Lock()
	if s.m == nil {
		s.m = map[string]map[chan struct{}]struct{}{}
	}
	if s.m[key] == nil {
		s.m[key] = map[chan struct{}]struct{}{}
	}
	s.m[key][ch] = struct{}{}
	s.mu.Unlock()
	return ch, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if set, ok := s.m[key]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(s.m, key)
			}
		}
	}
}

// end closes and forgets every channel registered under key.
func (s *streamSet) end(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.m[key] {
		close(ch)
	}
	delete(s.m, key)
}

// count is the number of registered streams (tests).
func (s *streamSet) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, set := range s.m {
		n += len(set)
	}
	return n
}

// sessionKey is the registry key of a session: the hex SHA-256 of its
// cookie value, so the plaintext is never kept as a key.
func sessionKey(cookie string) string {
	h := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(h[:])
}
