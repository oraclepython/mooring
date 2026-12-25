package api

import (
	"context"
	"sync"
)

// keyLocks is one lock per key in use; the zero value is ready.
type keyLocks struct {
	mu sync.Mutex
	m  map[string]*keyLock
	// waiting is a test seam: a lock finds its key held (nil: nothing).
	waiting func()
}

type keyLock struct {
	held chan struct{} // one slot: full while locked
	refs int           // holders and waiters
}

// lock takes key's lock and returns its unlock, or ctx's error.
func (k *keyLocks) lock(ctx context.Context, key string) (func(), error) {
	k.mu.Lock()
	l := k.m[key]
	if l == nil {
		if k.m == nil {
			k.m = map[string]*keyLock{}
		}
		l = &keyLock{held: make(chan struct{}, 1)}
		k.m[key] = l
	}
	l.refs++
	k.mu.Unlock()
	release := func() {
		k.mu.Lock()
		defer k.mu.Unlock()
		if l.refs--; l.refs == 0 {
			delete(k.m, key)
		}
	}
	select {
	case l.held <- struct{}{}:
	default:
		if k.waiting != nil {
			k.waiting()
		}
		select {
		case l.held <- struct{}{}:
		case <-ctx.Done():
			release()
			return nil, context.Cause(ctx)
		}
	}
	return func() {
		<-l.held
		release()
	}, nil
}
