package bus_test

import (
	"context"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func (t *faultyTx) Registered(s string) (bus.Registered, bool, error) {
	if err := t.hit("Registered"); err != nil {
		return bus.Registered{}, false, err
	}
	return t.Tx.Registered(s)
}

func (t *faultyTx) CrewInsert(m bus.CrewMessage) (int64, error) {
	if err := t.hit("CrewInsert"); err != nil {
		return 0, err
	}
	return t.Tx.CrewInsert(m)
}

func (t *faultyTx) CrewLatest(c, id string) (bus.CrewMessage, bool, error) {
	if err := t.hit("CrewLatest"); err != nil {
		return bus.CrewMessage{}, false, err
	}
	return t.Tx.CrewLatest(c, id)
}

func (t *faultyTx) CrewAt(c, id string, rev int) (bus.CrewMessage, bool, error) {
	if err := t.hit("CrewAt"); err != nil {
		return bus.CrewMessage{}, false, err
	}
	return t.Tx.CrewAt(c, id, rev)
}

func (t *faultyTx) CrewLatestShort(c, w string, k bus.MsgKind, re string) (bus.CrewMessage, bool, error) {
	if err := t.hit("CrewLatestShort"); err != nil {
		return bus.CrewMessage{}, false, err
	}
	return t.Tx.CrewLatestShort(c, w, k, re)
}

func (t *faultyTx) CrewSetState(c, id string, rev int, s bus.RootState) error {
	if err := t.hit("CrewSetState"); err != nil {
		return err
	}
	return t.Tx.CrewSetState(c, id, rev, s)
}

func (t *faultyTx) CrewInbox(q bus.InboxRead) (bus.InboxPage, error) {
	if err := t.hit("CrewInbox"); err != nil {
		return bus.InboxPage{}, err
	}
	return t.Tx.CrewInbox(q)
}

func (t *faultyTx) CrewReplyCount(c, id string) (int, error) {
	if err := t.hit("CrewReplyCount"); err != nil {
		return 0, err
	}
	return t.Tx.CrewReplyCount(c, id)
}

func (t *faultyTx) CrewReplies(c, id string, limit int) ([]bus.CrewMessage, error) {
	if err := t.hit("CrewReplies"); err != nil {
		return nil, err
	}
	return t.Tx.CrewReplies(c, id, limit)
}

func (t *faultyTx) CrewByScope(c, scope string, limit int) ([]bus.CrewMessage, error) {
	if err := t.hit("CrewByScope"); err != nil {
		return nil, err
	}
	return t.Tx.CrewByScope(c, scope, limit)
}

func (t *faultyTx) CrewLastSeq(c string) (int64, error) {
	if err := t.hit("CrewLastSeq"); err != nil {
		return 0, err
	}
	return t.Tx.CrewLastSeq(c)
}

func (t *faultyTx) CrewCursor(c, r, lane string) (int64, error) {
	if err := t.hit("CrewCursor"); err != nil {
		return 0, err
	}
	return t.Tx.CrewCursor(c, r, lane)
}

func (t *faultyTx) CrewSetCursor(c, r, lane string, n int64) error {
	if err := t.hit("CrewSetCursor"); err != nil {
		return err
	}
	return t.Tx.CrewSetCursor(c, r, lane, n)
}

func (e *env) lastSeq(t *testing.T) (n int64) {
	t.Helper()
	if err := e.d.Tx(context.Background(), func(x bus.Tx) (err error) { n, err = x.CrewLastSeq("crew"); return err }); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) cursor(t *testing.T, reader string) (n int64) {
	t.Helper()
	if err := e.d.Tx(context.Background(), func(x bus.Tx) (err error) { n, err = x.CrewCursor("crew", reader, bus.LaneDirect); return err }); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestCrewStoreFailureIsInternalAndRollsBack: every store call a crew call makes can fail; the
// caller gets internal with no detail of the cause, and a write leaves nothing behind.
func TestCrewStoreFailureIsInternalAndRollsBack(t *testing.T) {
	ctx := context.Background()
	rev2 := task("a", "aa-1", "b")
	rev2.Rev, rev2.Body = 2, "again"
	relay := info("a", "aa-2", "b")
	relay.By, relay.Via = "c", "a"
	withRe := info("b", "bb-1", "a")
	withRe.Re = "aa-1@1"
	withSup := info("b", "bb-1", "a")
	withSup.Sup = "aa-1@1"
	shortTo := short(bus.MsgAck, "b", "aa-1@1", "x")
	shortTo.To = "a"
	ack := short(bus.MsgAck, "b", "aa-1@1", "x")
	acked := int64(1)
	thread := func(id, scope string) func(*bus.Bus) error {
		return func(b *bus.Bus) error { _, err := b.Threads(ctx, crewTok, id, scope); return err }
	}
	inbox := func(q bus.InboxQuery) func(*bus.Bus) error {
		return func(b *bus.Bus) error { _, err := b.CrewInbox(ctx, crewTok, q); return err }
	}
	sendOp := func(m bus.CrewMessage) func(*bus.Bus) error {
		return func(b *bus.Bus) error { _, err := b.Send(ctx, crewTok, m); return err }
	}
	for _, c := range []struct {
		name, method string
		nth          int
		op           func(*bus.Bus) error
		writes       bool
	}{
		{"send: writer", "Registered", 1, sendOp(task("a", "aa-2", "b")), true},
		{"send: to", "Registered", 2, sendOp(task("a", "aa-2", "b")), true},
		{"send: by", "Registered", 3, sendOp(relay), true},
		{"send: root lookup", "CrewLatest", 1, sendOp(task("a", "aa-2", "b")), true},
		{"send: insert", "CrewInsert", 1, sendOp(task("a", "aa-2", "b")), true},
		{"send: supersede", "CrewSetState", 1, sendOp(rev2), true},
		{"send: insert of a new rev", "CrewInsert", 1, sendOp(rev2), true},
		{"send: re", "CrewAt", 1, sendOp(withRe), true},
		{"send: sup", "CrewAt", 1, sendOp(withSup), true},
		{"short: writer", "Registered", 1, sendOp(ack), true},
		{"short: to", "Registered", 2, sendOp(shortTo), true},
		{"short: re", "CrewAt", 1, sendOp(ack), true},
		{"short: key lookup", "CrewLatestShort", 1, sendOp(ack), true},
		{"short: insert", "CrewInsert", 1, sendOp(ack), true},
		{"short: fold, root", "CrewLatest", 1, sendOp(ack), true},
		{"short: fold, state", "CrewSetState", 1, sendOp(ack), true},
		{"inbox: reader", "Registered", 1, inbox(read("b")), false},
		{"inbox: cursor", "CrewCursor", 1, inbox(read("b")), false},
		{"inbox with an ack: reader", "Registered", 1, inbox(bus.InboxQuery{Reader: "b", Ack: &acked}), false},
		{"inbox with an ack: cursor", "CrewCursor", 1, inbox(bus.InboxQuery{Reader: "b", Ack: &acked}), false},
		{"inbox: ack bound", "CrewLastSeq", 1, inbox(bus.InboxQuery{Reader: "b", Ack: &acked}), false},
		{"inbox: ack store", "CrewSetCursor", 1, inbox(bus.InboxQuery{Reader: "b", Ack: &acked}), false},
		{"inbox: read", "CrewInbox", 1, inbox(read("b")), false},
		{"thread: root", "CrewLatest", 1, thread("aa-1", ""), false},
		{"thread: replies", "CrewReplies", 1, thread("aa-1", ""), false},
		{"thread: scope", "CrewByScope", 1, thread("", "repo#1"), false},
		{"thread: scope reply count", "CrewReplyCount", 1, thread("", "repo#1"), false},
	} {
		e := newCrews(t)
		e.send(t, crewTok, task("a", "aa-1", "b"))
		before, cursor := e.lastSeq(t), e.cursor(t, "b")
		f := &faulty{Store: e.d, method: c.method, nth: c.nth}
		be := errWithCode(t, c.op(bus.New(f, e.now, e.l)), bus.CodeInternal)
		if strings.Contains(be.What+be.Valid+be.Fix+be.Error(), "secret") {
			t.Errorf("%s: the error leaks the cause: %v", c.name, be)
		}
		if f.calls < c.nth {
			t.Errorf("%s: the %s call number %d never happened (%d calls)", c.name, c.method, c.nth, f.calls)
		}
		if c.writes && e.lastSeq(t) != before {
			t.Errorf("%s: a failed write left a message behind", c.name)
		}
		if e.cursor(t, "b") != cursor {
			t.Errorf("%s: a failed call moved the cursor", c.name)
		}
	}
}
