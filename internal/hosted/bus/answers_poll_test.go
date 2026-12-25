package bus_test

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// fakeTimer is a long-poll timer a test fires by hand.
type fakeTimer struct {
	started chan time.Duration
	fire    chan time.Time
	stopped atomic.Int32
}

func newFakeTimer(t *testing.T, b *bus.Bus) *fakeTimer {
	ft := &fakeTimer{started: make(chan time.Duration, 8), fire: make(chan time.Time, 1)}
	b.SetTimer(func(d time.Duration) (<-chan time.Time, func()) {
		ft.started <- d
		return ft.fire, func() { ft.stopped.Add(1) }
	})
	return ft
}

// waitStarted blocks until the waiter has started its timer, which it does only after reading the
// store and finding nothing.
func (f *fakeTimer) waitStarted(t *testing.T) time.Duration {
	t.Helper()
	select {
	case d := <-f.started:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("the waiter never started its timer")
		return 0
	}
}

type pollResult struct {
	u   bus.Updates
	err error
}

func poll(b *bus.Bus, ctx context.Context, p bus.Principal, since int64, wait time.Duration) <-chan pollResult {
	ch := make(chan pollResult, 1)
	go func() {
		u, err := b.Answers(ctx, p, since, wait)
		ch <- pollResult{u, err}
	}()
	return ch
}

func within(t *testing.T, ch <-chan pollResult, d time.Duration, what string) pollResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(d):
		t.Fatalf("%s: no return within %v", what, d)
		return pollResult{}
	}
}

func TestAnswersLongPollWakesOnCommit(t *testing.T) {
	e := newEnv(t)
	ft := newFakeTimer(t, e.b)
	res := poll(e.b, context.Background(), cinode, 0, 20*time.Second)
	ft.waitStarted(t) // the waiter has read the store, found nothing and is waiting
	e.post(t, duet, toCrew("wake-up"))
	start := time.Now() // after the commit: its fsync is not the wake being timed
	r := within(t, res, 5*time.Second, "waiter")
	if took := time.Since(start); took > wakeBound {
		t.Errorf("waiter returned %v after the commit, want within %v", took, wakeBound)
	}
	if r.err != nil || len(r.u.Events) != 1 || r.u.Events[0].Handle != "wake-up" {
		t.Errorf("result = %+v: the wake must bring what the store holds", r)
	}
	if ft.stopped.Load() != 1 {
		t.Error("the timeout timer was not stopped")
	}
}

// A page holds at most 100 updates even when events the node caused sit between them: the cap
// counts what is returned, and Next stops at the 100th update, not at the end of what was read.
func TestAnswersPageCapCountsUpdatesNotEvents(t *testing.T) {
	e := newEnv(t)
	for i := range 50 {
		e.post(t, cinode, draft(bus.KindQuestion, "own"+string(rune('a'+i%26))+string(rune('a'+i/26)), bus.UrgencyDigest))
	}
	for i := range 150 {
		e.post(t, duet, toCrew("h"+string(rune('a'+i/26))+string(rune('a'+i%26))))
	}
	first := e.answers(t, cinode, 0, 0)
	if len(first.Events) != 100 {
		t.Fatalf("first page has %d updates, want 100", len(first.Events))
	}
	second := e.answers(t, cinode, first.Next, 0)
	if len(second.Events) != 50 || second.Events[0].Seq <= first.Events[99].Seq {
		t.Errorf("second page has %d updates starting at %d, want the 50 after %d", len(second.Events), second.Events[0].Seq, first.Events[99].Seq)
	}
}

func TestAnswersLongPollWakesOnReply(t *testing.T) {
	e := newEnv(t)
	other := e.post(t, node("ci-2", "crew"), draft(bus.KindQuestion, "q", bus.UrgencyDigest)).Item
	next := e.answers(t, cinode, 0, 0).Next
	ft := newFakeTimer(t, e.b)
	res := poll(e.b, context.Background(), cinode, next, 20*time.Second)
	ft.waitStarted(t)
	if _, err := e.b.Reply(context.Background(), duet, other.ID, "an answer", bus.SeverityNormal, bus.UrgencyDigest); err != nil {
		t.Fatal(err)
	}
	r := within(t, res, 5*time.Second, "waiter")
	if r.err != nil || len(r.u.Events) != 1 || r.u.Events[0].Message == nil || r.u.Events[0].Message.Body != "an answer" {
		t.Errorf("result = %+v", r)
	}
}

// countingStore counts EventsSince calls, one per read a waiter makes.
type countingStore struct {
	bus.Store
	reads *atomic.Int32
}

func (c countingStore) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	return c.Store.Tx(ctx, func(x bus.Tx) error { return fn(countingTx{x, c.reads}) })
}

func (c countingStore) Read(ctx context.Context, fn func(bus.Reader) error) error {
	return c.Tx(ctx, func(x bus.Tx) error { return fn(x) })
}

type countingTx struct {
	bus.Tx
	reads *atomic.Int32
}

func (c countingTx) EventsSince(s string, since int64, limit int) ([]bus.Event, error) {
	c.reads.Add(1)
	return c.Tx.EventsSince(s, since, limit)
}

func TestAnswersLongPollIgnoresOtherSwarms(t *testing.T) {
	e := newEnv(t)
	var reads atomic.Int32
	b := bus.New(countingStore{e.d, &reads}, e.now, e.l)
	ft := newFakeTimer(t, b)
	res := poll(b, context.Background(), cinode, 0, 20*time.Second)
	ft.waitStarted(t)
	if got := reads.Load(); got != 1 {
		t.Fatalf("reads before any commit = %d, want 1", got)
	}
	if _, err := b.Post(context.Background(), duet, func() bus.Draft { d := toCrew("elsewhere"); d.To = "client"; return d }()); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-res:
		t.Fatalf("a post to another swarm woke the waiter: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	if got := reads.Load(); got != 1 {
		t.Errorf("reads after another swarm's commit = %d, want 1: the waiter must not wake", got)
	}
	ft.fire <- time.Now()
	r := within(t, res, 5*time.Second, "waiter after its timeout")
	if r.err != nil || len(r.u.Events) != 0 || r.u.Next != 0 {
		t.Errorf("timed-out result = %+v, want empty with Next == since", r)
	}
}

func TestAnswersLongPollTimesOutEmpty(t *testing.T) {
	e := newEnv(t)
	ft := newFakeTimer(t, e.b)
	e.post(t, cinode, draft(bus.KindQuestion, "mine", bus.UrgencyDigest)) // the node's own event is not news
	res := poll(e.b, context.Background(), cinode, 0, 10*time.Second)
	if d := ft.waitStarted(t); d != 10*time.Second {
		t.Errorf("timer = %v, want the wait asked for", d)
	}
	ft.fire <- time.Now()
	r := within(t, res, 5*time.Second, "waiter")
	if r.err != nil || len(r.u.Events) != 0 {
		t.Errorf("result = %+v, want empty", r)
	}
	if r.u.Next == 0 {
		t.Error("Next = 0: it must pass the node's own event")
	}
}

func TestAnswersLongPollKeepsWaitingThroughOwnEvents(t *testing.T) {
	e := newEnv(t)
	ft := newFakeTimer(t, e.b)
	res := poll(e.b, context.Background(), cinode, 0, 10*time.Second)
	ft.waitStarted(t)
	e.post(t, cinode, draft(bus.KindQuestion, "mine", bus.UrgencyDigest)) // wakes the swarm, but is not news to this node
	select {
	case r := <-res:
		t.Fatalf("returned on the node's own event: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	e.post(t, duet, toCrew("news"))
	r := within(t, res, 5*time.Second, "waiter")
	if len(r.u.Events) != 1 || r.u.Events[0].Handle != "news" {
		t.Errorf("result = %+v", r)
	}
}

func TestAnswersWaitIsCappedAt25s(t *testing.T) {
	e := newEnv(t)
	ft := newFakeTimer(t, e.b)
	res := poll(e.b, context.Background(), cinode, 0, time.Hour)
	if d := ft.waitStarted(t); d != 25*time.Second {
		t.Errorf("timer = %v, want 25s", d)
	}
	ft.fire <- time.Now()
	within(t, res, 5*time.Second, "waiter")
}

func TestAnswersZeroOrNegativeWaitDoesNotBlock(t *testing.T) {
	e := newEnv(t)
	ft := newFakeTimer(t, e.b)
	for _, w := range []time.Duration{0, -time.Second} {
		within(t, poll(e.b, context.Background(), cinode, 0, w), 5*time.Second, "no-wait read")
	}
	select {
	case <-ft.started:
		t.Error("a timer was started for a read that does not wait")
	default:
	}
}

func TestAnswersLongPollCancelReturnsAtOnce(t *testing.T) {
	e := newEnv(t)
	ft := newFakeTimer(t, e.b)
	before := runtime.NumGoroutine()
	var results []<-chan pollResult
	var cancels []context.CancelFunc
	for range 20 {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		results = append(results, poll(e.b, ctx, cinode, 0, 20*time.Second))
		ft.waitStarted(t)
	}
	for _, c := range cancels {
		c()
	}
	for _, r := range results {
		got := within(t, r, 5*time.Second, "cancelled waiter")
		if !errors.Is(got.err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", got.err)
		}
	}
	if ft.stopped.Load() != 20 {
		t.Errorf("%d timers stopped, want 20", ft.stopped.Load())
	}
	deadline := time.Now().Add(5 * time.Second)
	for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := runtime.NumGoroutine(); n > before+2 {
		t.Errorf("%d goroutines after the waiters left, %d before", n, before)
	}
}

func TestAnswersLongPollSeesACommitBetweenReadAndWait(t *testing.T) {
	// The waiter subscribes before it reads, so a commit that lands at any point is seen: here,
	// posts race with a stream of polls and none is lost.
	e := newEnv(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := range 30 {
			d := toCrew("p" + string(rune('a'+i)))
			if _, err := e.b.Post(context.Background(), duet, d); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	var since int64
	got := 0
	deadline := time.Now().Add(20 * time.Second)
	for got < 30 && time.Now().Before(deadline) {
		u, err := e.b.Answers(context.Background(), cinode, since, 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		got += len(u.Events)
		since = u.Next
	}
	<-done
	if got != 30 {
		t.Errorf("saw %d of 30 posts", got)
	}
}

// afterFirstTx runs a hook once, right after the first transaction it runs has ended.
type afterFirstTx struct {
	bus.Store
	first bool
	hook  func()
}

func (a *afterFirstTx) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	err := a.Store.Tx(ctx, fn)
	if a.first {
		a.first = false
		a.hook()
	}
	return err
}

func (a *afterFirstTx) Read(ctx context.Context, fn func(bus.Reader) error) error {
	return a.Tx(ctx, func(x bus.Tx) error { return fn(x) })
}

// A commit that lands after the waiter's read and before it waits must still wake it: it
// subscribes before it reads. The post here runs synchronously between the two.
func TestAnswersLongPollCommitAfterReadBeforeWait(t *testing.T) {
	e := newEnv(t)
	w := &afterFirstTx{Store: e.d, first: true}
	b := bus.New(w, e.now, e.l)
	w.hook = func() {
		if _, err := b.Post(context.Background(), duet, toCrew("late")); err != nil {
			t.Error(err)
		}
	}
	newFakeTimer(t, b)
	r := within(t, poll(b, context.Background(), cinode, 0, 20*time.Second), 5*time.Second, "waiter")
	if r.err != nil || len(r.u.Events) != 1 || r.u.Events[0].Handle != "late" {
		t.Errorf("result = %+v, want the post that landed between the read and the wait", r)
	}
}
