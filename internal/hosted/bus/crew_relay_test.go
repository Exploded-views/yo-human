package bus_test

import (
	"context"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// by with via names the original author of a relayed word. With a proven writer (a session token)
// a relayed ack, nack, blocked, done or revoke is stored and shown, and changes no state: only the
// session itself may move a task by its own word.

var (
	tokB = bus.Principal{Kind: bus.PrincipalNode, Name: "b", Swarm: "crew", Session: "b"}
	tokC = bus.Principal{Kind: bus.PrincipalNode, Name: "c", Swarm: "crew", Session: "c"}
)

var relayModes = []struct {
	name     string
	required bool
}{{"optional", false}, {"required", true}}

// forgeries are the words c relays in another's name: by is the one whose word would count.
var forgeries = []struct {
	kind bus.MsgKind
	by   string
}{
	{bus.MsgDone, "b"},
	{bus.MsgAck, "b"},
	{bus.MsgNack, "b"},
	{bus.MsgBlocked, "b"},
	{bus.MsgRevoke, "a"},
}

// relayEnv holds the task aa-1 from a to b, sent with a's session token, on a bus in the mode.
func relayEnv(t *testing.T, required bool) *env {
	t.Helper()
	e := newCrews(t)
	if required {
		e.b = e.required()
	}
	e.send(t, tokA, task("a", "aa-1", "b"))
	return e
}

// thread is aa-1's thread, read with a session token so that both modes allow it.
func (e *env) thread(t *testing.T) bus.CrewThread {
	t.Helper()
	th := e.threads(t, tokA, "aa-1", "")
	if len(th) != 1 {
		t.Fatalf("thread aa-1: %d threads", len(th))
	}
	return th[0]
}

// relayed is c's message of kind k on aa-1, naming by as its author.
func relayed(k bus.MsgKind, by string) bus.CrewMessage {
	m := short(k, "c", "aa-1@1", "relayed")
	m.By, m.Via = by, "c"
	return m
}

// wantStoredRelay checks the thread shows c's relayed word as sent.
func wantStoredRelay(t *testing.T, th bus.CrewThread, k bus.MsgKind, by string) {
	t.Helper()
	if len(th.Replies) != 1 {
		t.Fatalf("%d replies in the thread, want the relayed %s", len(th.Replies), k)
	}
	r := th.Replies[0]
	if r.Kind != k || r.Writer != "c" || r.By != by || r.Via != "c" || !r.WriterVerified {
		t.Errorf("reply = %s writer %q by %q via %q verified %v, want %s c, %s, c, verified",
			r.Kind, r.Writer, r.By, r.Via, r.WriterVerified, k, by)
	}
}

func TestARelayedWordFromAProvenWriterChangesNoState(t *testing.T) {
	for _, mode := range relayModes {
		for _, f := range forgeries {
			t.Run(mode.name+"/"+string(f.kind), func(t *testing.T) {
				e := relayEnv(t, mode.required)
				res := e.send(t, tokC, relayed(f.kind, f.by))
				if res.Outcome != bus.OutcomeCreated {
					t.Errorf("outcome = %s, want created", res.Outcome)
				}
				th := e.thread(t)
				wantStoredRelay(t, th, f.kind, f.by)
				if th.State != bus.StateRootOpen || th.Root.State != bus.StateRootOpen {
					t.Errorf("state = %s, root.State = %s, want open", th.State, th.Root.State)
				}
			})
		}
	}
}

// wantAfterForgery sends c's forged word, then the owner of the word's own, and checks the state
// after each.
func wantAfterForgery(t *testing.T, required bool, k bus.MsgKind, p bus.Principal, want bus.RootState) {
	t.Helper()
	e := relayEnv(t, required)
	e.send(t, tokC, relayed(k, p.Session))
	if got := e.thread(t).State; got != bus.StateRootOpen {
		t.Errorf("after a forged %s: %s, want open", k, got)
	}
	e.send(t, p, short(k, p.Session, "aa-1@1", "my own word"))
	if got := e.thread(t).State; got != want {
		t.Errorf("after %s's own %s: %s, want %s", p.Session, k, got, want)
	}
}

func TestTheOwnersWordStillCountsAfterAForgery(t *testing.T) {
	for _, mode := range relayModes {
		t.Run(mode.name, func(t *testing.T) {
			wantAfterForgery(t, mode.required, bus.MsgDone, tokB, bus.StateRootDone)
			wantAfterForgery(t, mode.required, bus.MsgRevoke, tokA, bus.StateRootRevoked)
		})
	}
}

func TestASessionTokensOwnWordMovesTheState(t *testing.T) {
	for _, mode := range relayModes {
		t.Run(mode.name, func(t *testing.T) {
			e := relayEnv(t, mode.required)
			for _, step := range []struct {
				p    bus.Principal
				kind bus.MsgKind
				want bus.RootState
			}{{tokB, bus.MsgAck, bus.StateRootAcked}, {tokB, bus.MsgDone, bus.StateRootDone}} {
				e.send(t, step.p, short(step.kind, step.p.Session, "aa-1@1", "own"))
				if got := e.thread(t).State; got != step.want {
					t.Errorf("after %s: %s, want %s", step.kind, got, step.want)
				}
			}
			e = relayEnv(t, mode.required)
			e.send(t, tokA, short(bus.MsgRevoke, "a", "aa-1@1", "withdrawn"))
			if got := e.thread(t).State; got != bus.StateRootRevoked {
				t.Errorf("after a's revoke: %s, want revoked", got)
			}
		})
	}
}

func TestAShortKindResentWithASessionTokenKeepsTheFirstMark(t *testing.T) {
	e := rootAtoB(t)
	m := short(bus.MsgAck, "b", "aa-1@1", "got it")
	e.send(t, crewTok, m)
	r := e.send(t, tokB, m)
	if r.Outcome != bus.OutcomeUnchanged || r.Message.WriterVerified {
		t.Errorf("resend = %v verified %v, want unchanged, not verified", r.Outcome, r.Message.WriterVerified)
	}
	var stored bus.CrewMessage
	var found bool
	err := e.d.Tx(context.Background(), func(x bus.Tx) (err error) {
		stored, found, err = x.CrewLatestShort("crew", "b", bus.MsgAck, "aa-1@1")
		return err
	})
	if err != nil || !found || stored.WriterVerified {
		t.Errorf("stored ack: found %v verified %v err %v, want found, not verified", found, stored.WriterVerified, err)
	}
}
