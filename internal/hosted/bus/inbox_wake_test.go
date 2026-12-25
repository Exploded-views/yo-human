package bus_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// afterSecondTx runs a hook once, right after the second transaction it runs has ended, reads
// counted too. A waiting inbox call opens the reader in the first and reads in the second.
type afterSecondTx struct {
	bus.Store
	ended atomic.Int32
	hook  func()
}

func (a *afterSecondTx) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	return a.after(a.Store.Tx(ctx, fn))
}

func (a *afterSecondTx) Read(ctx context.Context, fn func(bus.Reader) error) error {
	return a.after(a.Store.Read(ctx, fn))
}

// after counts an ended transaction and passes its error on.
func (a *afterSecondTx) after(err error) error {
	if a.ended.Add(1) == 2 {
		a.hook()
	}
	return err
}

// heldTx is a store that holds a write transaction at the end of its function, the work done and
// not committed, until let is closed. It takes one write only.
type heldTx struct {
	bus.Store
	held, let chan struct{}
}

func (h heldTx) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	return h.Store.Tx(ctx, func(x bus.Tx) error {
		if err := fn(x); err != nil {
			return err
		}
		close(h.held)
		select {
		case <-h.let:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
}

// A call that reads while a send is still open finds nothing and waits; the send's commit wakes
// it. The timer never fires, so only the wake can end the call.
func TestInboxReadBesideAnOpenSendIsWokenByItsCommit(t *testing.T) {
	e := newCrews(t)
	w := heldTx{e.d, make(chan struct{}), make(chan struct{})}
	b := bus.New(w, e.now, e.l)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ft := newFakeTimer(t, b)
	sent := make(chan error, 1)
	go func() {
		_, err := b.Send(ctx, crewTok, task("a", "aa-1", "b"))
		sent <- err
	}()
	select {
	case <-w.held:
	case err := <-sent:
		t.Fatalf("the send ended before it was held: %v", err)
	}
	q := read("b")
	q.Wait = 20 * time.Second
	res := pollInbox(b, ctx, q)
	ft.waitStarted(t) // the call has read, found nothing and started its wait
	close(w.let)
	r := inboxWithin(t, res, "waiter")
	if r.err != nil || len(r.r.Messages) != 1 || r.r.Messages[0].ID != "aa-1" {
		t.Errorf("result = %+v, want the message of the send that was open, once", r)
	}
	if err := <-sent; err != nil {
		t.Errorf("Send: %v", err)
	}
	if started, stopped := len(ft.started), ft.stopped.Load(); started != 0 || stopped != 1 {
		t.Errorf("timer started %d more times and stopped %d, want 0 and 1: one wait, ended by the wake", started, stopped)
	}
}

// A send that lands after the waiting call's read and before it waits must still wake it: it
// subscribes before it reads. The send here runs synchronously between the two, and the timer
// never fires, so only the wake can end the call.
func TestInboxLongPollCommitAfterReadBeforeWait(t *testing.T) {
	e := newCrews(t)
	w := &afterSecondTx{Store: e.d}
	b := bus.New(w, e.now, e.l)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	w.hook = func() {
		if _, err := b.Send(ctx, crewTok, task("a", "aa-1", "b")); err != nil {
			t.Error(err)
		}
	}
	ft := newFakeTimer(t, b)
	q := read("b")
	q.Wait = 20 * time.Second
	r := inboxWithin(t, pollInbox(b, ctx, q), "waiter")
	if r.err != nil || len(r.r.Messages) != 1 || r.r.Messages[0].ID != "aa-1" {
		t.Errorf("result = %+v, want the message sent between the read and the wait", r)
	}
	if started, stopped := len(ft.started), ft.stopped.Load(); started != 1 || stopped != 1 {
		t.Errorf("timer started %d times and stopped %d, want 1 and 1: the first read must find nothing and the wake end the wait", started, stopped)
	}
}
