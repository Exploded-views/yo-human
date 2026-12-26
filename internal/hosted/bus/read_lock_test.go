package bus_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// holdWriteLock opens a write transaction on d and keeps it open until release is called. release
// also runs at cleanup, may be called twice, and returns once the transaction has ended.
func holdWriteLock(t *testing.T, d *db.DB) (release func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	held, let, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var txErr error
	go func() {
		defer close(done)
		txErr = d.Tx(ctx, func(bus.Tx) error {
			close(held)
			select {
			case <-let:
			case <-ctx.Done():
			}
			return nil
		})
	}()
	var once sync.Once
	release = func() {
		once.Do(func() {
			close(let)
			<-done
			cancel()
			if txErr != nil {
				t.Errorf("the transaction that held the write lock: %v", txErr)
			}
		})
	}
	t.Cleanup(release)
	select {
	case <-held:
	case <-done:
		t.Fatalf("the write lock was not taken: %v", txErr)
	}
	return release
}

type readCall func(context.Context) (any, error)

// lockedRead writes its data and returns the read to make and what that read must give.
type lockedRead struct {
	name    string
	prepare func(t *testing.T, e *env) (readCall, any)
}

func messageIDsOf(ms []bus.CrewMessage) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.ID)
	}
	return out
}

func inboxCall(e *env, q bus.InboxQuery) readCall {
	return func(ctx context.Context) (any, error) {
		r, err := e.b.CrewInbox(ctx, crewTok, q)
		return messageIDsOf(r.Messages), err
	}
}

func prepareInbox(t *testing.T, e *env) (readCall, any) {
	e.send(t, crewTok, task("a", "aa-1", "b"))
	return inboxCall(e, read("b")), []string{"aa-1"}
}

func prepareInboxSince(t *testing.T, e *env) (readCall, any) {
	first := e.send(t, crewTok, task("a", "aa-1", "b")).Message
	e.send(t, crewTok, task("a", "aa-2", "b"))
	q := read("b")
	q.Since = &first.Seq
	return inboxCall(e, q), []string{"aa-2"}
}

func prepareInboxWait(t *testing.T, e *env) (readCall, any) {
	e.send(t, crewTok, task("a", "aa-1", "b"))
	q := read("b")
	q.Wait = 10 * time.Second
	return inboxCall(e, q), []string{"aa-1"}
}

type threadGist struct {
	Root    string
	State   bus.RootState
	Count   int
	Replies []string
}

func prepareThreads(id, scope string, replies []string) func(*testing.T, *env) (readCall, any) {
	return func(t *testing.T, e *env) (readCall, any) {
		e.send(t, crewTok, task("a", "aa-1", "b"))
		e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "got it"))
		call := func(ctx context.Context) (any, error) {
			ths, err := e.b.Threads(ctx, crewTok, id, scope)
			out := []threadGist{}
			for _, th := range ths {
				out = append(out, threadGist{th.Root.ID, th.State, th.ReplyCount, bodies(th.Replies)})
			}
			return out, err
		}
		return call, []threadGist{{"aa-1", bus.StateRootAcked, 1, replies}}
	}
}

func (e *env) answeredQuestion(t *testing.T) bus.Item {
	t.Helper()
	q := e.questionItem(t)
	if _, err := e.b.RecordAnswer(context.Background(), duet, answerIn(q)); err != nil {
		t.Fatalf("RecordAnswer: %v", err)
	}
	return q
}

func (e *env) replyTo(t *testing.T, p bus.Principal, id, body string) {
	t.Helper()
	if _, err := e.b.Reply(context.Background(), p, id, body, bus.SeverityNormal, bus.UrgencyDigest); err != nil {
		t.Fatalf("Reply: %v", err)
	}
}

func updatesGist(ups []bus.Update) []string {
	out := []string{}
	for _, u := range ups {
		text := ""
		if u.Record != nil {
			text = u.Record.Text
		}
		out = append(out, fmt.Sprintf("%s %s %s", u.Type, u.ItemID, text))
	}
	return out
}

func prepareAnswers(t *testing.T, e *env) (readCall, any) {
	q := e.answeredQuestion(t)
	call := func(ctx context.Context) (any, error) {
		u, err := e.b.Answers(ctx, cinode, 0, 0)
		return updatesGist(u.Events), err
	}
	return call, []string{fmt.Sprintf("%s %s use 8080", bus.EventAnswerRecorded, q.ID)}
}

type itemGist struct {
	ID       string
	Messages []string
	Decision string
}

func prepareItem(p bus.Principal) func(*testing.T, *env) (readCall, any) {
	return func(t *testing.T, e *env) (readCall, any) {
		q := e.answeredQuestion(t)
		e.replyTo(t, duet, q.ID, "on it")
		call := func(ctx context.Context) (any, error) {
			v, err := e.b.Item(ctx, p, q.ID)
			g := itemGist{ID: v.Item.ID, Messages: []string{}}
			for _, m := range v.Messages {
				g.Messages = append(g.Messages, m.Body)
			}
			if v.Decision != nil {
				g.Decision = v.Decision.Text
			}
			return g, err
		}
		return call, itemGist{q.ID, []string{"on it"}, "use 8080"}
	}
}

type inboxGist struct{ Questions, Threads []string }

func prepareDuetInbox(t *testing.T, e *env) (readCall, any) {
	q := e.questionItem(t)
	th := e.post(t, duet, toCrew("t1")).Item
	e.replyTo(t, cinode, th.ID, "done")
	call := func(ctx context.Context) (any, error) {
		in, err := e.b.Inbox(ctx, duet, 0)
		return inboxGist{ids(in.Groups[bus.KindQuestion]), ids(in.Threads)}, err
	}
	return call, inboxGist{[]string{q.ID}, []string{th.ID}}
}

func prepareSwarmStatus(t *testing.T, e *env) (readCall, any) {
	if err := e.b.PushStatus(context.Background(), cinode, validStatus("crew")); err != nil {
		t.Fatalf("PushStatus: %v", err)
	}
	want, err := e.b.SwarmStatus(context.Background(), duet, "crew")
	if err != nil || len(want) != 1 || want[0].Swarm != "crew" {
		t.Fatalf("SwarmStatus before the lock = %+v, %v, want the pushed document", want, err)
	}
	call := func(ctx context.Context) (any, error) { return e.b.SwarmStatus(ctx, duet, "crew") }
	return call, want
}

func prepareWaiting(t *testing.T, e *env) (readCall, any) {
	e.questionItem(t)
	e.post(t, cinode, draft(bus.KindBlocker, "b1", bus.UrgencyDigest))
	call := func(ctx context.Context) (any, error) { return e.b.Waiting(ctx) }
	return call, 2
}

func lockedReads() []lockedRead {
	return []lockedRead{
		{"crew inbox without ack", prepareInbox},
		{"crew inbox with since", prepareInboxSince},
		{"crew inbox with a wait and a message there", prepareInboxWait},
		{"threads by id", prepareThreads("aa-1", "", []string{"got it"})},
		{"threads by scope", prepareThreads("", "repo#1", []string{})},
		{"answers without a wait", prepareAnswers},
		{"item as a node", prepareItem(cinode)},
		{"item as Duet", prepareItem(duet)},
		{"Duet's inbox", prepareDuetInbox},
		{"swarm status", prepareSwarmStatus},
		{"waiting count", prepareWaiting},
	}
}

func causeOf(err error) error {
	if be, ok := bus.AsError(err); ok {
		return be.Cause()
	}
	return nil
}

func TestReadingCallsDoNotWaitForTheWriteLock(t *testing.T) {
	for _, c := range lockedReads() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newCrews(t)
			call, want := c.prepare(t, e)
			holdWriteLock(t, e.d)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			got, err := call(ctx)
			if err != nil {
				t.Fatalf("with the write lock held: %v (cause: %v)", err, causeOf(err))
			}
			same(t, c.name, got, want)
		})
	}
}

func TestInboxWithAnAckStillNeedsTheWriteLock(t *testing.T) {
	e := newCrews(t)
	first := e.send(t, crewTok, task("a", "aa-1", "b")).Message
	e.send(t, crewTok, task("a", "aa-2", "b"))
	release := holdWriteLock(t, e.d)
	q := read("b")
	q.Ack = &first.Seq
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := e.b.CrewInbox(ctx, crewTok, q); err == nil {
		t.Error("an inbox call with an ack succeeded while the write lock was held")
	}
	release()
	got := e.crewInbox(t, crewTok, read("b"))
	same(t, "a plain read after the refused ack", messageIDsOf(got.Messages), []string{"aa-1", "aa-2"})
}

func TestInboxReadSeesTheCommitBeforeIt(t *testing.T) {
	e := newCrews(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var last int64
	for i := range 50 {
		id := fmt.Sprintf("aa-%d", i+1)
		sent := e.send(t, crewTok, info("a", id, "b"))
		since := last
		got, err := e.b.CrewInbox(ctx, crewTok, bus.InboxQuery{Reader: "b", Since: &since})
		if err != nil {
			t.Fatalf("CrewInbox after %s: %v", id, err)
		}
		same(t, "the read right after the send", messageIDsOf(got.Messages), []string{id})
		last = sent.Message.Seq
	}
}

// txCount counts the transactions of one kind: those open, and all that were ever begun.
type txCount struct{ open, begun atomic.Int32 }

func (c *txCount) during(run func() error) error {
	c.begun.Add(1)
	c.open.Add(1)
	defer c.open.Add(-1)
	return run()
}

// openStore counts write transactions and read ones, each on their own.
type openStore struct {
	bus.Store
	writes, reads *txCount
}

func newOpenStore(d *db.DB) openStore { return openStore{d, &txCount{}, &txCount{}} }

func (s openStore) Tx(ctx context.Context, fn func(bus.Tx) error) error {
	return s.writes.during(func() error { return s.Store.Tx(ctx, fn) })
}

func (s openStore) Read(ctx context.Context, fn func(bus.Reader) error) error {
	return s.reads.during(func() error { return s.Store.Read(ctx, fn) })
}

// wantAsleep fails the test unless no transaction is open now, and none is open or begun for a while.
func (s openStore) wantAsleep(t *testing.T) {
	t.Helper()
	writes, reads := s.writes.begun.Load(), s.reads.begun.Load()
	if reads == 0 {
		t.Fatal("the waiting call never read the store")
	}
	for end := time.Now().Add(200 * time.Millisecond); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if w, r := s.writes.open.Load(), s.reads.open.Load(); w+r != 0 {
			t.Fatalf("%d writes and %d reads open while the call waits, want none", w, r)
		}
	}
	if w, r := s.writes.begun.Load(), s.reads.begun.Load(); w != writes || r != reads {
		t.Errorf("%d writes and %d reads begun while the call waits with no commit, want none", w-writes, r-reads)
	}
}

func waitingInboxHoldsNoTransaction(t *testing.T) {
	e := newCrews(t)
	s := newOpenStore(e.d)
	b := bus.New(s, e.now, e.l)
	ft := newFakeTimer(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	q := read("b")
	q.Wait = 20 * time.Second
	res := pollInbox(b, ctx, q)
	ft.waitStarted(t)
	s.wantAsleep(t)
	if _, err := b.Send(ctx, crewTok, task("a", "aa-1", "b")); err != nil {
		t.Fatalf("Send: %v", err)
	}
	r := inboxWithin(t, res, "waiter")
	if r.err != nil {
		t.Fatalf("CrewInbox: %v", r.err)
	}
	same(t, "the woken read", messageIDsOf(r.r.Messages), []string{"aa-1"})
}

func waitingAnswersHoldsNoTransaction(t *testing.T) {
	e := newEnv(t)
	q := e.questionItem(t)
	next := e.answers(t, cinode, 0, 0).Next
	s := newOpenStore(e.d)
	b := bus.New(s, e.now, e.l)
	ft := newFakeTimer(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	res := poll(b, ctx, cinode, next, 20*time.Second)
	ft.waitStarted(t)
	s.wantAsleep(t)
	if _, err := b.RecordAnswer(ctx, duet, answerIn(q)); err != nil {
		t.Fatalf("RecordAnswer: %v", err)
	}
	r := within(t, res, 5*time.Second, "waiter")
	if r.err != nil {
		t.Fatalf("Answers: %v", r.err)
	}
	same(t, "the woken read", updatesGist(r.u.Events), []string{fmt.Sprintf("%s %s use 8080", bus.EventAnswerRecorded, q.ID)})
}

func TestAWaitingCallHoldsNoTransaction(t *testing.T) {
	t.Run("crew inbox", waitingInboxHoldsNoTransaction)
	t.Run("answers", waitingAnswersHoldsNoTransaction)
}
