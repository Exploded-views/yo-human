package bus_test

import (
	"context"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// TestCrewMessagesNeverCrossCrews: every path that reads or names a message answers a caller of
// another crew exactly as it answers a caller asking for an id that does not exist.
func TestCrewMessagesNeverCrossCrews(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	m := task("a", "aa-2", "b")
	m.Scope = "secret-scope"
	e.send(t, crewTok, m)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "x"))
	e.send(t, otherTok, task("x", "xx-1", "y"))

	ctx := context.Background()
	_, foreign := e.b.Threads(ctx, otherTok, "aa-1", "")
	_, missing := e.b.Threads(ctx, otherTok, "aa-9", "")
	same(t, "thread of another crew's id vs a missing one", errWithCode(t, foreign, bus.CodeNotFound), errWithCode(t, missing, bus.CodeNotFound))

	if th := e.threads(t, otherTok, "", "secret-scope"); len(th) != 0 {
		t.Errorf("another crew's scope listed %d threads", len(th))
	}
	if th := e.threads(t, otherTok, "", "repo#1"); len(th) != 1 || th[0].Root.ID != "xx-1" {
		t.Errorf("the other crew's own scope lists %+v", th)
	}

	// re and sup naming another crew's message.
	n := info("y", "yy-1", "x")
	n.Re = "aa-1@1"
	wantCode(t, e.sendErr(otherTok, n), bus.CodeNotFound)
	n.Re, n.Sup = "", "aa-1@1"
	wantCode(t, e.sendErr(otherTok, n), bus.CodeNotFound)
	wantCode(t, e.sendErr(otherTok, short(bus.MsgDone, "y", "aa-1@1", "x")), bus.CodeNotFound)

	// An inbox of another crew's session, and a reader from the wrong crew.
	wantCode(t, errOf(e.b.CrewInbox(ctx, otherTok, read("b"))), bus.CodeForbidden)
	for _, q := range []bus.InboxQuery{read("x"), read("y"), {Reader: "y", Since: ptr(0)}} {
		for _, got := range e.crewInbox(t, otherTok, q).Messages {
			if got.Crew != "other" {
				t.Errorf("the other crew's inbox holds %+v", got)
			}
		}
	}
	// The same id in a reply listing: a's thread is a's alone.
	if got := e.threads(t, crewTok, "aa-1", "")[0].Replies; len(got) != 1 {
		t.Errorf("replies = %d", len(got))
	}
}
