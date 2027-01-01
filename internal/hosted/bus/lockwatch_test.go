package bus_test

import (
	"context"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func TestLockWatchTravelsInTheContext(t *testing.T) {
	parent := context.Background()
	ctx, w := bus.WatchLock(parent)
	derived, cancel := context.WithCancel(ctx)
	defer cancel()
	if w.Waiting() {
		t.Error("a new watch is waiting")
	}
	if bus.LockWatchOf(ctx) != w || bus.LockWatchOf(derived) != w {
		t.Fatal("the context does not carry the watch it was given with")
	}
	bus.LockWatchOf(derived).Set(true)
	if !w.Waiting() {
		t.Error("a mark set through the context is not read from the watch")
	}
	_, other := bus.WatchLock(parent)
	if other.Waiting() {
		t.Error("two watches on one parent share a mark")
	}
	w.Set(false)
	if bus.LockWatchOf(derived).Waiting() {
		t.Error("the mark was not taken back")
	}
}

func TestAContextWithoutALockWatch(t *testing.T) {
	w := bus.LockWatchOf(context.Background())
	if w != nil {
		t.Fatalf("watch = %v, want nil", w)
	}
	w.Set(true) // takes no mark, and does not panic
}
