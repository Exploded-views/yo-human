package bus_test

import (
	"context"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// sweepWithin runs one due sweep on b at pastDue, giving it at most limit.
func sweepWithin(b *bus.Bus, limit time.Duration) ([]bus.CrewMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return b.DueSweep(ctx, pastDue(), dueGrace)
}

// quietSweep is one case where a sweep has nothing to send; prepare writes its data.
type quietSweep struct {
	name    string
	prepare func(t *testing.T, e *env)
}

func prepareNoLine(*testing.T, *env) {}

// prepareAnsweredLine leaves bb-1 overdue and still open, with its addressee's answer.
func prepareAnsweredLine(t *testing.T, e *env) {
	t.Helper()
	e.send(t, crewTok, task("b", "bb-1", "c"))
	e.send(t, crewTok, answerTo("bb-1@1"))
	if got := e.state(t, "bb-1"); got != bus.StateRootOpen {
		t.Fatalf("answered line: state %q, want open", got)
	}
}

// prepareNudgedLine leaves an overdue line to the session to whose nudges an earlier sweep sent.
func prepareNudgedLine(to string, nudged ...string) func(*testing.T, *env) {
	return func(t *testing.T, e *env) {
		t.Helper()
		root := task("b", "bb-1", to)
		e.send(t, crewTok, root)
		wantNudges(t, "the earlier sweep", e.sweep(t, pastDue()), root, nudged...)
	}
}

func TestASweepWithNothingToSendDoesNotWaitForTheWriteLock(t *testing.T) {
	for _, c := range []quietSweep{
		{"no overdue line", prepareNoLine},
		{"an answered line that is still open", prepareAnsweredLine},
		{"a line whose nudges were all sent", prepareNudgedLine("c", "c", "a")},
		{"a line to a lead whose nudges were all sent", prepareNudgedLine("a", "a", "b")},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCrews(t)
			c.prepare(t, e)
			holdWriteLock(t, e.d)
			got, err := sweepWithin(e.b, 2*time.Second)
			if err != nil {
				t.Fatalf("with the write lock held: %v (cause: %v)", err, causeOf(err))
			}
			if len(got) != 0 {
				t.Fatalf("nudged %v, want none", recipients(got))
			}
		})
	}
}

func TestASweepWithANudgeToSendNeedsTheWriteLock(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	release := holdWriteLock(t, e.d)
	if got, err := sweepWithin(e.b, 300*time.Millisecond); err == nil {
		t.Errorf("a sweep with a nudge to send succeeded while the write lock was held: nudged %v", recipients(got))
	}
	release()
	wantNudges(t, "the sweep after the release", e.sweep(t, pastDue()), root, "c", "a")
}

func TestASweepSendsOnlyTheNudgeThatIsStillOwed(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	wantNudges(t, "first sweep", e.sweep(t, pastDue()), root, "c", "a")
	if err := e.d.SetRegistry(bus.Registered{Session: "b", Crew: "crew", Prefix: "bb", Role: bus.RoleLead}); err != nil {
		t.Fatalf("SetRegistry: %v", err)
	}
	wantNudges(t, "sweep after b became a lead", e.sweep(t, pastDue()), root, "b")
}

// The sweep's first look goes through the overdue lines oldest first: one that owes nothing must not
// end it.
func TestASweepLooksPastALineWhoseNudgesWereAllSent(t *testing.T) {
	e := newCrews(t)
	done := task("b", "bb-1", "c")
	e.send(t, crewTok, done)
	wantNudges(t, "the first sweep", e.sweep(t, pastDue()), done, "c", "a")
	owed := task("c", "cc-1", "b")
	e.send(t, crewTok, owed)
	wantNudges(t, "the sweep after the second line", e.sweep(t, pastDue()), owed, "b", "a")
	if again := e.sweep(t, pastDue()); len(again) != 0 {
		t.Fatalf("the sweep after that: nudged %v, want none", recipients(again))
	}
}

// afterReadStore runs hook once, after the first Read through it has ended.
type afterReadStore struct {
	bus.Store
	hook func()
	ran  bool
}

func (s *afterReadStore) Read(ctx context.Context, fn func(bus.Reader) error) error {
	err := s.Store.Read(ctx, fn)
	if !s.ran {
		s.ran = true
		s.hook()
	}
	return err
}

// sweepWithHook runs one sweep that calls hook between its first Read and what follows. The hook
// writes through e, not through the wrapped store.
func (e *env) sweepWithHook(t *testing.T, hook func()) []bus.CrewMessage {
	t.Helper()
	s := &afterReadStore{Store: e.d, hook: hook}
	got, err := sweepWithin(bus.New(s, e.now, e.l), 10*time.Second)
	if err != nil {
		t.Fatalf("DueSweep: %v (cause: %v)", err, causeOf(err))
	}
	if !s.ran {
		t.Fatal("the sweep made no Read, so nothing happened between its first look and its transaction")
	}
	return got
}

func TestASweepDecidesUnderTheWriteLock(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	got := e.sweepWithHook(t, func() { e.send(t, crewTok, answerTo("bb-1@1")) })
	if len(got) != 0 {
		t.Fatalf("answered before the transaction: nudged %v, want none", recipients(got))
	}
	for _, reader := range []string{"c", "a"} {
		if in := e.watcherIn(t, reader); len(in) != 0 {
			t.Fatalf("%s's inbox holds %+v, want no watcher message", reader, in)
		}
	}
}

// nudgesFor picks the nudges about root's rev out of ms.
func nudgesFor(ms []bus.CrewMessage, root bus.CrewMessage) []bus.CrewMessage {
	var out []bus.CrewMessage
	for _, m := range ms {
		if m.Re == root.ID+"@"+itoa(root.Rev) {
			out = append(out, m)
		}
	}
	return out
}

func lateLineAlone(t *testing.T) {
	e := newCrews(t)
	late := task("b", "bb-1", "c")
	if got := e.sweepWithHook(t, func() { e.send(t, crewTok, late) }); len(got) != 0 {
		t.Fatalf("nothing owed at the first look: nudged %v, want none", recipients(got))
	}
	wantNudges(t, "the next sweep", e.sweep(t, pastDue()), late, "c", "a")
	if again := e.sweep(t, pastDue()); len(again) != 0 {
		t.Fatalf("the sweep after that: nudged %v, want none", recipients(again))
	}
}

func lateLineBesideAnOwedOne(t *testing.T) {
	e := newCrews(t)
	owed, late := task("c", "cc-1", "b"), task("b", "bb-1", "c")
	e.send(t, crewTok, owed)
	got := e.sweepWithHook(t, func() { e.send(t, crewTok, late) })
	if len(got) != 4 {
		t.Fatalf("nudged %v, want the two nudges of each line", recipients(got))
	}
	wantNudges(t, "the owed line", nudgesFor(got, owed), owed, "b", "a")
	wantNudges(t, "the late line", nudgesFor(got, late), late, "c", "a")
	if again := e.sweep(t, pastDue()); len(again) != 0 {
		t.Fatalf("the next sweep: nudged %v, want none", recipients(again))
	}
}

func TestALineThatFallsDueAfterTheFirstLookIsNotLost(t *testing.T) {
	t.Run("nothing else is owed", lateLineAlone)
	t.Run("another line is owed", lateLineBesideAnOwedOne)
}

// The timer never fires, so only the wake of the sweep's commit can end the waiting call.
func TestASweepWakesAWaitingInbox(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	ft := newFakeTimer(t, e.b)
	q := read("a")
	q.Wait = 20 * time.Second
	res := pollInbox(e.b, ctx, q)
	ft.waitStarted(t) // the call has read, found nothing and started its wait
	if _, err := sweepWithin(e.b, 10*time.Second); err != nil {
		t.Fatalf("DueSweep: %v (cause: %v)", err, causeOf(err))
	}
	r := inboxWithin(t, res, "waiter")
	if r.err != nil || len(r.r.Messages) != 1 || r.r.Messages[0].Writer != "watcher" || r.r.Messages[0].To != "a" {
		t.Errorf("result = %+v, want the one nudge to a", r)
	}
}

func revisedBetweenTheLooks(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	rev2 := task("b", "bb-1", "c")
	rev2.Rev, rev2.Due, rev2.Eta, rev2.Body = 2, later().Add(2*time.Hour), later().Add(3*time.Hour), "new words"
	if got := e.sweepWithHook(t, func() { e.send(t, crewTok, rev2) }); len(got) != 0 {
		t.Fatalf("revised before the transaction: nudged %v, want none", recipients(got))
	}
}

func newLeadBetweenTheLooks(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	got := e.sweepWithHook(t, func() {
		if err := e.d.SetRegistry(bus.Registered{Session: "b", Crew: "crew", Prefix: "bb", Role: bus.RoleLead}); err != nil {
			t.Fatalf("SetRegistry: %v", err)
		}
	})
	wantNudges(t, "b became a lead before the transaction", got, root, "c", "a", "b")
}

func TestASweepSeesWhatChangedBetweenItsTwoLooks(t *testing.T) {
	t.Run("the line is revised", revisedBetweenTheLooks)
	t.Run("the crew gets a new lead", newLeadBetweenTheLooks)
}
