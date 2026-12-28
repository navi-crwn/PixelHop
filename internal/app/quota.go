package app

import (
	"context"
	"sync"

	"github.com/navi-crwn/pixelhop/internal/db"
)

// turns lets the requests of one person (a member, an address) take turns, and nobody waits for somebody else.
// quota: a member's uploads take turns from "how much is used" to "the row is stored", so requests that arrive
// together cannot all pass the same reading of the quota. The server is one process on one database, so an
// in-memory lock is enough.
type turns[K comparable] struct {
	mu     sync.Mutex
	m      map[K]*turn
	atOnce int // how many may have a turn at the same time; 0 is one
}

type turn struct {
	turn chan struct{} // holds one token for everybody who has a turn
	refs int           // callers holding or waiting for it
}

func (q *turns[K]) lock(ctx context.Context, id K) bool {
	q.mu.Lock()
	l := q.m[id]
	if l == nil {
		if q.m == nil {
			q.m = map[K]*turn{}
		}
		l = &turn{turn: make(chan struct{}, max(q.atOnce, 1))}
		q.m[id] = l
	}
	l.refs++
	q.mu.Unlock()
	select {
	case l.turn <- struct{}{}:
		return true
	case <-ctx.Done():
		q.forget(id, l)
		return false
	}
}

func (q *turns[K]) unlock(id K) {
	q.mu.Lock()
	l := q.m[id]
	q.mu.Unlock()
	<-l.turn
	q.forget(id, l)
}

func (q *turns[K]) forget(id K, l *turn) {
	q.mu.Lock()
	if l.refs--; l.refs == 0 {
		delete(q.m, id)
	}
	q.mu.Unlock()
}

// reserveQuota checks that n more bytes fit in u's quota. When they do, the
// member's lock stays held and done must be called once the file is stored
// (or has failed): check, store and commit happen as one step. When they do
// not fit (or the request was cancelled while waiting), nothing is held and
// used says what the member is using now. Guests have no quota: the answer is
// always yes, with a done that does nothing.
func (a *App) reserveQuota(ctx context.Context, u *db.User, n int64) (done func(), used int64, ok bool) {
	if u == nil {
		return func() {}, 0, true
	}
	if !a.quota.lock(ctx, u.ID) {
		return nil, 0, false
	}
	used, _ = a.db.UserStorage(ctx, u.ID)
	if used+n > u.QuotaBytes {
		a.quota.unlock(u.ID)
		return nil, used, false
	}
	var once sync.Once
	return func() { once.Do(func() { a.quota.unlock(u.ID) }) }, used, true
}
