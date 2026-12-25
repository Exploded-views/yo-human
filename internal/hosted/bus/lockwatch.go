package bus

import (
	"context"
	"sync/atomic"
)

// LockWatch says whether a call is still waiting for the store's write lock. It travels in the
// call's context: a Store marks it around the begin of a write transaction, and whoever made the
// context reads it when the call fails. It is safe for concurrent use.
type LockWatch struct{ waiting atomic.Bool }

type lockWatchKey struct{}

// WatchLock returns ctx carrying a new watch, and that watch.
func WatchLock(ctx context.Context) (context.Context, *LockWatch) {
	w := &LockWatch{}
	return context.WithValue(ctx, lockWatchKey{}, w), w
}

// LockWatchOf is the watch ctx carries, or nil.
func LockWatchOf(ctx context.Context) *LockWatch {
	w, _ := ctx.Value(lockWatchKey{}).(*LockWatch)
	return w
}

// Set marks whether the call is waiting. A nil watch takes no mark.
func (w *LockWatch) Set(waiting bool) {
	if w != nil {
		w.waiting.Store(waiting)
	}
}

// Waiting reports the last mark.
func (w *LockWatch) Waiting() bool { return w.waiting.Load() }
