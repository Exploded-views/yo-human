package bus_test

import (
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// What a relay rule must not break: a session's own word, the state already reached, the crew
// token's rule, and the ways out of a root that was itself relayed.

// stateOf is the derived state of root id, read with a session token.
func (e *env) stateOf(t *testing.T, id string) bus.RootState {
	t.Helper()
	th := e.threads(t, tokA, id, "")
	if len(th) != 1 {
		t.Fatalf("thread %s: %d threads", id, len(th))
	}
	return th[0].State
}

func TestAProvenWordNamingItselfByAndViaCounts(t *testing.T) {
	for _, mode := range relayModes {
		t.Run(mode.name, func(t *testing.T) {
			e := relayEnv(t, mode.required)
			m := short(bus.MsgDone, "b", "aa-1@1", "mine")
			m.By, m.Via = "b", "b"
			e.send(t, tokB, m)
			if got := e.stateOf(t, "aa-1"); got != bus.StateRootDone {
				t.Errorf("state = %s, want done", got)
			}
		})
	}
}

func TestARelayedDoneOrRevokeLeavesAnAckedTaskAcked(t *testing.T) {
	for _, mode := range relayModes {
		t.Run(mode.name, func(t *testing.T) {
			e := relayEnv(t, mode.required)
			e.send(t, tokB, short(bus.MsgAck, "b", "aa-1@1", "got it"))
			e.send(t, tokC, relayed(bus.MsgDone, "b"))
			e.send(t, tokC, relayed(bus.MsgRevoke, "a"))
			th := e.thread(t)
			if th.State != bus.StateRootAcked || len(th.Replies) != 3 {
				t.Errorf("state = %s with %d replies, want acked with 3", th.State, len(th.Replies))
			}
		})
	}
}

func TestARelayedWordWithTheCrewTokenCountsAsBys(t *testing.T) {
	for _, c := range []struct {
		kind bus.MsgKind
		by   string
		want bus.RootState
	}{
		{bus.MsgAck, "b", bus.StateRootAcked},
		{bus.MsgNack, "b", bus.StateRootAcked},
		{bus.MsgBlocked, "b", bus.StateRootAcked},
		{bus.MsgRevoke, "a", bus.StateRootRevoked},
	} {
		t.Run(string(c.kind), func(t *testing.T) {
			e := rootAtoB(t)
			e.send(t, crewTok, relayed(c.kind, c.by))
			if got := e.state(t, "aa-1"); got != c.want {
				t.Errorf("a %s by %s via c: %s, want %s", c.kind, c.by, got, c.want)
			}
		})
	}
}

func TestAProvenRelayResentWithTheCrewTokenStillChangesNoState(t *testing.T) {
	e := relayEnv(t, false)
	e.send(t, tokC, relayed(bus.MsgDone, "b"))
	r := e.send(t, crewTok, relayed(bus.MsgDone, "b"))
	if r.Outcome != bus.OutcomeUnchanged {
		t.Errorf("outcome = %s, want unchanged", r.Outcome)
	}
	if got := e.stateOf(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("state = %s, want open", got)
	}
}

// relayedRoot holds cc-1, a task to b that c relayed as a's with its own session token.
func relayedRoot(t *testing.T, required bool) *env {
	t.Helper()
	e := newCrews(t)
	if required {
		e.b = e.required()
	}
	m := task("c", "cc-1", "b")
	m.By, m.Via = "a", "c"
	e.send(t, tokC, m)
	return e
}

func TestTheRelayerCannotRevokeARootItRelayed(t *testing.T) {
	for _, mode := range relayModes {
		t.Run(mode.name, func(t *testing.T) {
			e := relayedRoot(t, mode.required)
			e.send(t, tokC, short(bus.MsgRevoke, "c", "cc-1@1", "as myself"))
			m := short(bus.MsgRevoke, "c", "cc-1@1", "as a")
			m.By, m.Via = "a", "c"
			e.send(t, tokC, m)
			if got := e.stateOf(t, "cc-1"); got != bus.StateRootOpen {
				t.Errorf("state = %s, want open", got)
			}
		})
	}
}

// wantWayOut fails unless the sends close a fresh relayed root as want.
func wantWayOut(t *testing.T, required bool, p bus.Principal, want bus.RootState, sends ...bus.CrewMessage) {
	t.Helper()
	e := relayedRoot(t, required)
	for _, m := range sends {
		e.send(t, p, m)
	}
	if got := e.stateOf(t, "cc-1"); got != want {
		t.Errorf("after %s's word: %s, want %s", p.Session, got, want)
	}
}

func TestARelayedRootHasThreeWaysOut(t *testing.T) {
	for _, mode := range relayModes {
		t.Run(mode.name, func(t *testing.T) {
			wantWayOut(t, mode.required, tokB, bus.StateRootDone, short(bus.MsgDone, "b", "cc-1@1", "finished"))
			wantWayOut(t, mode.required, tokA, bus.StateRootRevoked, short(bus.MsgRevoke, "a", "cc-1@1", "withdrawn"))
			own := task("c", "cc-1", "b")
			own.Rev, own.Body = 2, "now as my own word"
			wantWayOut(t, mode.required, tokC, bus.StateRootRevoked, own, short(bus.MsgRevoke, "c", "cc-1@2", "withdrawn"))
		})
	}
}
