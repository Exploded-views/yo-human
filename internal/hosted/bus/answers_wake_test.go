package bus_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// wakeBound is how long after a write returns its waiter may take to return. It is 10x below the
// 20 s wait and generous because a shared runner is slow; that the timeout did not return the
// waiter is asserted on the fake timer, and a re-read on a tick by TestAnswersParkedWaiterDoesNotReread.
const wakeBound = 2 * time.Second

// wakeOnWrite parks a cinode waiter at the current cursor with a 20 s wait, runs write, and
// requires the waiter back within wakeBound of write returning (the write's own commit is not
// timed) with the timeout timer stopped.
func wakeOnWrite(t *testing.T, e *env, write func()) bus.Updates {
	t.Helper()
	next := e.answers(t, cinode, 0, 0).Next
	ft := newFakeTimer(t, e.b)
	res := poll(e.b, context.Background(), cinode, next, 20*time.Second)
	ft.waitStarted(t)
	write()
	start := time.Now()
	r := within(t, res, 5*time.Second, "waiter")
	if took := time.Since(start); took > wakeBound {
		t.Errorf("waiter returned %v after the write, want within %v", took, wakeBound)
	}
	// Only the test can send on the fake timer's channel and this helper never does, so a waiter
	// that returns was woken by the write; stopped once shows it left through the wake path.
	if ft.stopped.Load() != 1 {
		t.Errorf("timer stopped %d times, want 1: the waiter must leave by the wake and stop its timer", ft.stopped.Load())
	}
	if r.err != nil {
		t.Fatalf("err = %v", r.err)
	}
	return r.u
}

// slowCommitStore makes the next transaction after arm take slowCommit before it returns, which
// is the write a slow runner's fsync makes of a commit.
type slowCommitStore struct {
	bus.Store
	armed *atomic.Bool
}

const slowCommit = 300 * time.Millisecond

func (s slowCommitStore) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	err := s.Store.Tx(ctx, fn)
	if s.armed.CompareAndSwap(true, false) {
		time.Sleep(slowCommit)
	}
	return err
}

// TestWakeBoundExcludesASlowWrite: a write that takes 300 ms does not fail the wake bound, which
// times the wake and not the write.
func TestWakeBoundExcludesASlowWrite(t *testing.T) {
	e := newEnv(t)
	var armed atomic.Bool
	slow := *e
	slow.b = bus.New(slowCommitStore{e.d, &armed}, e.now, e.l)
	q := slow.questionItem(t)
	u := wakeOnWrite(t, &slow, func() {
		armed.Store(true)
		if _, err := slow.b.RecordAnswer(ctx, duet, answerIn(q)); err != nil {
			t.Fatal(err)
		}
	})
	if len(u.Events) != 1 || u.Events[0].Type != bus.EventAnswerRecorded {
		t.Errorf("updates = %+v, want the answer", u.Events)
	}
}

// TestAnswersParkedWaiterDoesNotReread: with no write, a parked waiter reads the store once and
// then not again for longer than wakeBound. This closes what the wide wakeBound leaves open: a
// waiter that re-reads on its own tick shorter than wakeBound would pass every wake test.
func TestAnswersParkedWaiterDoesNotReread(t *testing.T) {
	e := newEnv(t)
	var reads atomic.Int32
	b := bus.New(countingStore{e.d, &reads}, e.now, e.l)
	ft := newFakeTimer(t, b)
	res := poll(b, context.Background(), cinode, 0, 20*time.Second)
	ft.waitStarted(t)
	if got := reads.Load(); got != 1 {
		t.Fatalf("reads once parked = %d, want 1", got)
	}
	time.Sleep(wakeBound + 500*time.Millisecond)
	if got := reads.Load(); got != 1 {
		t.Errorf("reads after %v with no write = %d, want 1: the waiter must wake on a commit, not on a tick", wakeBound+500*time.Millisecond, got)
	}
	ft.fire <- time.Now()
	within(t, res, 5*time.Second, "waiter after its timeout")
}

func TestAnswersLongPollWakesOnAnswer(t *testing.T) {
	e := newEnv(t)
	q := e.questionItem(t)
	u := wakeOnWrite(t, e, func() {
		if _, err := e.b.RecordAnswer(ctx, duet, answerIn(q)); err != nil {
			t.Fatal(err)
		}
	})
	if len(u.Events) != 1 || u.Events[0].Type != bus.EventAnswerRecorded || u.Events[0].Record == nil || u.Events[0].Record.Text != "use 8080" {
		t.Errorf("updates = %+v, want the answer", u.Events)
	}
}

func TestAnswersLongPollWakesOnApproval(t *testing.T) {
	e := newEnv(t)
	it := e.approvalItem(t)
	u := wakeOnWrite(t, e, func() {
		if _, err := e.b.RecordApproval(ctx, passkey, approveIn(it)); err != nil {
			t.Fatal(err)
		}
	})
	if len(u.Events) != 1 || u.Events[0].Type != bus.EventApprovalRecorded || u.Events[0].Record == nil || u.Events[0].Record.Decision != bus.DecisionApprove {
		t.Errorf("updates = %+v, want the approval", u.Events)
	}
}

func TestAnswersLongPollWakesOnSupersede(t *testing.T) {
	e := newEnv(t)
	q := e.questionItem(t)
	if _, err := e.b.RecordAnswer(ctx, duet, answerIn(q)); err != nil {
		t.Fatal(err)
	}
	u := wakeOnWrite(t, e, func() {
		in := answerIn(q)
		in.Text = "use 9090"
		if _, err := e.b.RecordAnswer(ctx, deskP, in); err != nil {
			t.Fatal(err)
		}
	})
	var got []bus.EventType
	for _, up := range u.Events {
		got = append(got, up.Type)
	}
	same(t, "update types", got, []bus.EventType{bus.EventAnswerRecorded, bus.EventAnswerSuperseded})
}

func TestAnswersLongPollIgnoresAnswerInOtherSwarm(t *testing.T) {
	e := newEnv(t)
	q := e.post(t, node("ci-9", "client"), askQuestion("q-client")).Item
	next := e.answers(t, cinode, 0, 0).Next
	ft := newFakeTimer(t, e.b)
	res := poll(e.b, context.Background(), cinode, next, 20*time.Second)
	ft.waitStarted(t)
	if _, err := e.b.RecordAnswer(ctx, duet, answerIn(q)); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-res:
		t.Fatalf("an answer in another swarm woke the waiter: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	ft.fire <- time.Now()
	within(t, res, 5*time.Second, "waiter after its timeout")
}

// A relay's words_relayed is not an update, but the write still wakes the swarm's waiters (the
// rule on Bus.committed): the waiter looks again, finds nothing for it and waits on.
func TestAnswersLongPollWakesOnRelay(t *testing.T) {
	e := newEnv(t)
	var reads atomic.Int32
	b := bus.New(countingStore{e.d, &reads}, e.now, e.l)
	q := e.questionItem(t)
	ft := newFakeTimer(t, b)
	res := poll(b, context.Background(), cinode, e.answers(t, cinode, 0, 0).Next, 20*time.Second)
	ft.waitStarted(t)
	before := reads.Load()
	if _, err := b.RelayWords(ctx, duet, relayIn(q)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(200 * time.Millisecond)
	for reads.Load() == before && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if reads.Load() == before {
		t.Error("a relay did not wake the waiter: it never read again")
	}
	ft.fire <- time.Now()
	within(t, res, 5*time.Second, "waiter after its timeout")
}
