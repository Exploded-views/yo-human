package bus_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func read(reader string) bus.InboxQuery { return bus.InboxQuery{Reader: reader} }

func TestInboxHoldsWhatIsAddressedToTheReader(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, crewTok, info("a", "aa-2", "c"))
	e.send(t, crewTok, ask("c", "cc-1", "b"))
	got := e.crewInbox(t, crewTok, read("b"))
	if len(got.Messages) != 2 || got.Messages[0].ID != "aa-1" || got.Messages[1].ID != "cc-1" {
		t.Errorf("b's inbox = %v, want aa-1 and cc-1 in order", bodies(got.Messages))
	}
	if got.Next != got.Messages[1].Seq {
		t.Errorf("next = %d, want the last seq %d", got.Next, got.Messages[1].Seq)
	}
	if n := len(e.crewInbox(t, crewTok, read("a")).Messages); n != 0 {
		t.Errorf("a wrote everything it could see: its inbox has %d", n)
	}
}

// A reader's own messages are not news to it, even where they name its own thread or its own name.
func TestInboxNeverHoldsTheReadersOwnMessages(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, crewTok, short(bus.MsgRevoke, "a", "aa-1@1", "withdrawn")) // to defaults to the root's writer: a
	e.send(t, crewTok, info("a", "aa-2", "a"))                           // addressed to itself
	same(t, "a's own messages in a's inbox", e.count(t, read("a")), 0)
	same(t, "the same messages in b's inbox", e.count(t, read("b")), 1)
}

func TestInboxHoldsRepliesInThreadsTheReaderWrote(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	reply := info("c", "cc-1", "b") // addressed to b, but names a's thread
	reply.Re = "aa-1@1"
	e.send(t, crewTok, reply)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "got it"))
	got := e.crewInbox(t, crewTok, read("a")).Messages
	if len(got) != 2 || got[0].ID != "cc-1" || got[1].Kind != bus.MsgAck {
		t.Errorf("a's inbox = %+v, want the reply and the ack in a's thread", got)
	}
	if n := len(e.crewInbox(t, crewTok, read("c")).Messages); n != 0 {
		t.Errorf("c wrote the reply and is not in a's thread: inbox has %d", n)
	}
}

func TestInboxReaderMustBeASessionOfTheCallersCrew(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	for _, r := range []string{"x", "nobody"} {
		wantCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, read(r))), bus.CodeForbidden)
	}
	// A crew token must name its reader: an empty one is invalid, not forbidden.
	if be := errWithCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, read(""))), bus.CodeInvalid); be.What != "reader" {
		t.Errorf("an empty reader: What = %q, want reader", be.What)
	}
	wantCode(t, errOf(e.b.CrewInbox(context.Background(), otherTok, read("b"))), bus.CodeForbidden)
	wantCode(t, errOf(e.b.CrewInbox(context.Background(), duet, read("b"))), bus.CodeForbidden)
}

func errOf(_ bus.InboxResult, err error) error { return err }

func TestInboxFiltersByKindsAndScope(t *testing.T) {
	e := newCrews(t)
	m := task("a", "aa-1", "b")
	m.Scope = "one"
	e.send(t, crewTok, m)
	m = info("a", "aa-2", "b")
	m.Scope = "two"
	e.send(t, crewTok, m)
	e.send(t, crewTok, short(bus.MsgAck, "c", "aa-1@1", "x")) // addressed to a, not b
	q := read("b")
	q.Kinds = []bus.MsgKind{bus.MsgInfo}
	if got := e.crewInbox(t, crewTok, q).Messages; len(got) != 1 || got[0].ID != "aa-2" {
		t.Errorf("kinds=info: %+v", got)
	}
	q.Kinds = []bus.MsgKind{bus.MsgInfo, bus.MsgTask}
	q.Scope = "one"
	if got := e.crewInbox(t, crewTok, q).Messages; len(got) != 1 || got[0].ID != "aa-1" {
		t.Errorf("kinds=info,task scope=one: %+v", got)
	}
	q.Kinds = []bus.MsgKind{"gossip"}
	wantCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, q)), bus.CodeInvalid)
	q.Kinds, q.Scope = nil, "has space"
	wantCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, q)), bus.CodeInvalid)
}

func TestInboxReadingNeverMovesTheCursorOnlyAckDoes(t *testing.T) {
	e := newCrews(t)
	first := e.send(t, crewTok, task("a", "aa-1", "b")).Message
	second := e.send(t, crewTok, task("a", "aa-2", "b")).Message
	for range 3 { // reading again and again returns the same page
		same(t, "a read", e.count(t, read("b")), 2)
	}
	q := read("b")
	q.Ack = &first.Seq
	got := e.crewInbox(t, crewTok, q)
	same(t, "after the ack", bodies(got.Messages), []string{"do the thing"})
	same(t, "the ack is stored: a plain read", e.count(t, read("b")), 1)
	same(t, "the second message", got.Messages[0].Seq, second.Seq)
}

func TestInboxSinceOverridesTheCursorAndAckNeverLowersIt(t *testing.T) {
	e := newCrews(t)
	first := e.send(t, crewTok, task("a", "aa-1", "b")).Message
	second := e.send(t, crewTok, task("a", "aa-2", "b")).Message
	q := read("b")
	q.Ack = &first.Seq
	e.crewInbox(t, crewTok, q)
	q = read("b")
	q.Since = ptr(0)
	same(t, "since=0", e.count(t, q), 2)
	q.Since = &second.Seq
	got := e.crewInbox(t, crewTok, q)
	same(t, "since=last", []any{len(got.Messages), got.Next}, []any{0, second.Seq})
	same(t, "a plain read after a since", e.count(t, read("b")), 1)
	q = read("b")
	q.Ack = ptr(0)
	same(t, "ack 0 does not lower the cursor", e.count(t, q), 1)
	same(t, "a plain read after ack 0", e.count(t, read("b")), 1)
	e.send(t, crewTok, task("a", "aa-3", "c"))
	same(t, "c's cursor is its own", e.count(t, read("c")), 1)
}

func (e *env) count(t *testing.T, q bus.InboxQuery) int {
	t.Helper()
	return len(e.crewInbox(t, crewTok, q).Messages)
}

func TestInboxAckAndSinceMustBeSane(t *testing.T) {
	e := newCrews(t)
	last := e.send(t, crewTok, task("a", "aa-1", "b")).Message.Seq
	for _, f := range []func(*bus.InboxQuery){
		func(q *bus.InboxQuery) { q.Ack = ptr(-1) },
		func(q *bus.InboxQuery) { q.Ack = ptr(last + 1) },
		func(q *bus.InboxQuery) { q.Since = ptr(-1) },
	} {
		q := read("b")
		f(&q)
		wantCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, q)), bus.CodeInvalid)
	}
	if got := e.crewInbox(t, crewTok, read("b")); len(got.Messages) != 1 {
		t.Errorf("a refused call moved the cursor: %d messages", len(got.Messages))
	}
	q := read("b")
	q.Ack = &last
	e.crewInbox(t, crewTok, q) // the newest seq of the crew is a valid ack
	if got := e.crewInbox(t, crewTok, read("b")); len(got.Messages) != 0 {
		t.Errorf("inbox after acking everything has %d", len(got.Messages))
	}
}

func TestCrewInboxAckFromAnUnknownReaderIsRefused(t *testing.T) {
	e := newCrews(t)
	last := e.send(t, crewTok, task("a", "aa-1", "b")).Message.Seq
	q := read("nobody")
	plain := errWithCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, q)), bus.CodeForbidden)
	q.Ack = &last
	acking := errWithCode(t, errOf(e.b.CrewInbox(context.Background(), crewTok, q)), bus.CodeForbidden)
	same(t, "What with an ack", acking.What, plain.What)
	err := e.d.Tx(context.Background(), func(x bus.Tx) error {
		cursor, err := x.CrewCursor("crew", "nobody", bus.LaneDirect)
		same(t, "the cursor stored for the unknown reader", cursor, int64(0))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInboxPageHoldsAtMostMaxInbox(t *testing.T) {
	e := newCrews(t)
	for i := range bus.MaxInbox + 5 {
		e.send(t, crewTok, info("a", fmt.Sprintf("aa-%d", i+1), "b"))
	}
	first := e.crewInbox(t, crewTok, read("b"))
	if len(first.Messages) != bus.MaxInbox {
		t.Fatalf("first page has %d, want %d", len(first.Messages), bus.MaxInbox)
	}
	q := read("b")
	q.Since = &first.Next
	if second := e.crewInbox(t, crewTok, q); len(second.Messages) != 5 || second.Messages[0].Seq <= first.Next {
		t.Errorf("second page has %d messages", len(second.Messages))
	}
}

func TestInboxWaitBelowZeroOrAboveMaxIsClamped(t *testing.T) {
	e := newCrews(t)
	ft := newFakeTimer(t, e.b)
	q := read("b")
	q.Wait = time.Hour
	res := make(chan error, 1)
	go func() { _, err := e.b.CrewInbox(context.Background(), crewTok, q); res <- err }()
	if d := ft.waitStarted(t); d != bus.MaxWait {
		t.Errorf("timer = %v, want the cap %v", d, bus.MaxWait)
	}
	ft.fire <- time.Now()
	if err := <-res; err != nil {
		t.Fatal(err)
	}
	q.Wait = -time.Second // no wait at all
	if got := e.crewInbox(t, crewTok, q); len(got.Messages) != 0 {
		t.Errorf("got %v", got)
	}
}

type inboxResult struct {
	r   bus.InboxResult
	err error
}

func pollInbox(b *bus.Bus, ctx context.Context, q bus.InboxQuery) <-chan inboxResult {
	ch := make(chan inboxResult, 1)
	go func() {
		r, err := b.CrewInbox(ctx, crewTok, q)
		ch <- inboxResult{r, err}
	}()
	return ch
}

func inboxWithin(t *testing.T, ch <-chan inboxResult, what string) inboxResult {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(5 * time.Second):
		t.Fatalf("%s: no return within 5s", what)
		return inboxResult{}
	}
}

func TestInboxLongPollWakesOnASendToTheReader(t *testing.T) {
	e := newCrews(t)
	ft := newFakeTimer(t, e.b)
	q := read("b")
	q.Wait = 20 * time.Second
	res := pollInbox(e.b, context.Background(), q)
	ft.waitStarted(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	r := inboxWithin(t, res, "waiter")
	if r.err != nil || len(r.r.Messages) != 1 || r.r.Messages[0].ID != "aa-1" {
		t.Errorf("result = %+v", r)
	}
	if ft.stopped.Load() != 1 {
		t.Error("the timeout timer was not stopped")
	}
}

func TestInboxLongPollKeepsWaitingThroughOthersMessagesThenTimesOut(t *testing.T) {
	e := newCrews(t)
	ft := newFakeTimer(t, e.b)
	q := read("b")
	q.Wait = 10 * time.Second
	res := pollInbox(e.b, context.Background(), q)
	ft.waitStarted(t)
	e.send(t, crewTok, task("a", "aa-1", "c")) // wakes the crew, but is not b's
	select {
	case r := <-res:
		t.Fatalf("returned on a message for someone else: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	ft.fire <- time.Now()
	r := inboxWithin(t, res, "waiter after its timeout")
	if r.err != nil || len(r.r.Messages) != 0 || r.r.Next != 1 {
		t.Errorf("timed-out result = %+v, want empty with next == the last message it looked at (1)", r)
	}
}

func TestInboxLongPollIgnoresAnotherCrewsSends(t *testing.T) {
	e := newCrews(t)
	ft := newFakeTimer(t, e.b)
	q := read("b")
	q.Wait = 10 * time.Second
	res := pollInbox(e.b, context.Background(), q)
	ft.waitStarted(t)
	e.send(t, otherTok, task("x", "xx-1", "y"))
	select {
	case r := <-res:
		t.Fatalf("another crew's send woke the waiter: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	ft.fire <- time.Now()
	inboxWithin(t, res, "waiter")
}

func TestInboxLongPollCancelReturnsAtOnce(t *testing.T) {
	e := newCrews(t)
	ft := newFakeTimer(t, e.b)
	ctx, cancel := context.WithCancel(context.Background())
	q := read("b")
	q.Wait = 10 * time.Second
	res := pollInbox(e.b, ctx, q)
	ft.waitStarted(t)
	cancel()
	if r := inboxWithin(t, res, "waiter"); !errors.Is(r.err, context.Canceled) || len(r.r.Messages) != 0 {
		t.Errorf("result = %+v, want the context's error", r)
	}
	if _, err := e.b.CrewInbox(ctx, crewTok, read("b")); err == nil { // already cancelled
		t.Error("a cancelled context read the store")
	}
}

func TestInboxNeverShowsAnotherCrewsMessages(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, otherTok, task("x", "xx-1", "y"))
	for _, q := range []bus.InboxQuery{read("y"), {Reader: "y", Since: ptr(0)}} {
		got := e.crewInbox(t, otherTok, q).Messages
		if len(got) != 1 || got[0].ID != "xx-1" {
			t.Errorf("other's inbox = %+v, want only xx-1", got)
		}
	}
	for _, m := range e.crewInbox(t, crewTok, bus.InboxQuery{Reader: "b", Since: ptr(0)}).Messages {
		if strings.HasPrefix(m.ID, "xx") || m.Crew != "crew" {
			t.Errorf("crew's inbox holds %+v", m)
		}
	}
}
