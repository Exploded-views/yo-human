package bus_test

import (
	"context"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// Per-session tokens: a session token is a node token bound to one registered session, so the bus
// takes the writer and the reader from the token, not from the caller. crewTok (the crew's own
// token, Session empty) is the claimed path. The crew has sessions a and b (and c).

var tokA = bus.Principal{Kind: bus.PrincipalNode, Name: "a", Swarm: "crew", Session: "a"}

// required is a bus over the same database that refuses a crew token on send, inbox and thread.
func (e *env) required() *bus.Bus {
	l := e.l
	l.RequireSessionTokens = true
	return bus.New(e.d, e.now, l)
}

// forbidden checks err is a forbidden *bus.Error about what.
func forbidden(t *testing.T, err error, what string) {
	t.Helper()
	be := errWithCode(t, err, bus.CodeForbidden)
	if be.What != what {
		t.Errorf("forbidden about %q, want %q", be.What, what)
	}
}

func TestSendSessionTokenWriterIsProven(t *testing.T) {
	e := newCrews(t)
	r := e.send(t, tokA, info("a", "aa-1", "b"))
	if !r.Message.WriterVerified {
		t.Error("the sent message is not marked verified")
	}
	stored, err := e.revision(t, "aa-1", 1)
	if err != nil || stored.Writer != "a" || !stored.WriterVerified {
		t.Errorf("stored = writer %q verified %v err %v, want a, verified", stored.Writer, stored.WriterVerified, err)
	}
}

func TestSendSessionTokenFillsWriter(t *testing.T) {
	e := newCrews(t)
	e.send(t, tokA, info("", "aa-1", "b"))
	stored, err := e.revision(t, "aa-1", 1)
	if err != nil || stored.Writer != "a" || !stored.WriterVerified {
		t.Errorf("stored = writer %q verified %v err %v, want a, verified", stored.Writer, stored.WriterVerified, err)
	}
}

func TestSendSessionTokenOtherWriterForbidden(t *testing.T) {
	e := newCrews(t)
	forbidden(t, e.sendErr(tokA, info("b", "bb-1", "c")), "writer")
	if _, err := e.revision(t, "bb-1", 1); err == nil {
		t.Error("a message written as b with a's token was stored")
	}
}

func TestSendCrewTokenIsClaimed(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, info("a", "aa-1", "b"))
	stored, err := e.revision(t, "aa-1", 1)
	if err != nil || stored.Writer != "a" || stored.WriterVerified {
		t.Errorf("stored = writer %q verified %v err %v, want a, not verified", stored.Writer, stored.WriterVerified, err)
	}
}

func TestSendCrewTokenRefusedWhenRequired(t *testing.T) {
	e := newCrews(t)
	b := e.required()
	_, err := b.Send(context.Background(), crewTok, info("a", "aa-1", "b"))
	forbidden(t, err, "token")
	if _, err := e.revision(t, "aa-1", 1); err == nil {
		t.Error("a crew token's message was stored in required mode")
	}
	if _, err := b.Send(context.Background(), tokA, info("a", "aa-2", "b")); err != nil {
		t.Errorf("a session token in required mode: %v", err)
	}
}

func TestAResendWithASessionTokenKeepsTheFirstMark(t *testing.T) {
	e := newCrews(t)
	m := info("a", "aa-1", "b")
	e.send(t, crewTok, m)
	r := e.send(t, tokA, m)
	if r.Outcome != bus.OutcomeUnchanged || r.Message.WriterVerified {
		t.Errorf("resend = %v verified %v, want unchanged, not verified", r.Outcome, r.Message.WriterVerified)
	}
	stored, err := e.revision(t, "aa-1", 1)
	if err != nil || stored.WriterVerified {
		t.Errorf("stored rev 1: verified %v err %v, want not verified", stored.WriterVerified, err)
	}
	m.Rev = 2
	r = e.send(t, tokA, m)
	stored, err = e.revision(t, "aa-1", 2)
	if err != nil || !r.Message.WriterVerified || !stored.WriterVerified {
		t.Errorf("rev 2: verified %v, stored %v, err %v, want verified", r.Message.WriterVerified, stored.WriterVerified, err)
	}
}

func TestInboxSessionTokenOwnLaneOnly(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, info("c", "cc-1", "a"))
	e.send(t, crewTok, info("c", "cc-2", "b"))
	ctx := context.Background()

	_, err := e.b.CrewInbox(ctx, tokA, bus.InboxQuery{Reader: "b"})
	forbidden(t, err, "reader")

	_, err = e.b.CrewInbox(ctx, tokA, bus.InboxQuery{Reader: "b", Ack: ptr(1)})
	forbidden(t, err, "reader")
	var cursor int64
	if err := e.d.Tx(ctx, func(x bus.Tx) (err error) {
		cursor, err = x.CrewCursor("crew", "b", bus.LaneDirect)
		return err
	}); err != nil || cursor != 0 {
		t.Errorf("b's cursor = %d err %v after a's refused ack, want 0", cursor, err)
	}

	got := e.crewInbox(t, tokA, bus.InboxQuery{})
	if len(got.Messages) != 1 || got.Messages[0].ID != "cc-1" {
		t.Errorf("a's token with no reader read %v, want a's lane: cc-1", bodies(got.Messages))
	}
}

func TestInboxCrewTokenRefusedWhenRequired(t *testing.T) {
	e := newCrews(t)
	_, err := e.required().CrewInbox(context.Background(), crewTok, bus.InboxQuery{Reader: "a"})
	forbidden(t, err, "token")
}

func TestThreadCrewTokenRefusedWhenRequired(t *testing.T) {
	e := newCrews(t)
	e.send(t, tokA, info("a", "aa-1", "b"))
	e.send(t, crewTok, info("b", "bb-1", "a"))
	b := e.required()
	ctx := context.Background()
	sent := map[string]bool{"aa-1": true, "bb-1": false}
	for id, want := range sent {
		_, err := b.Threads(ctx, crewTok, id, "")
		forbidden(t, err, "token")
		th, err := b.Threads(ctx, tokA, id, "")
		if err != nil || len(th) != 1 {
			t.Fatalf("Threads(%s) with a session token in required mode: %d threads, err %v", id, len(th), err)
		}
		if th[0].Root.WriterVerified != want {
			t.Errorf("root %s WriterVerified = %v, want %v", id, th[0].Root.WriterVerified, want)
		}
	}
	_, err := b.Threads(ctx, crewTok, "", "repo#1")
	forbidden(t, err, "token")
	th, err := b.Threads(ctx, tokA, "", "repo#1")
	if err != nil || len(th) != len(sent) {
		t.Fatalf("Threads by scope with a session token in required mode: %d threads, err %v", len(th), err)
	}
	for _, one := range th {
		if want := sent[one.Root.ID]; one.Root.WriterVerified != want {
			t.Errorf("by scope: root %s WriterVerified = %v, want %v", one.Root.ID, one.Root.WriterVerified, want)
		}
	}
}
