package bus_test

import (
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// root sends a task aa-1 from a to b and returns the env.
func rootAtoB(t *testing.T) *env {
	t.Helper()
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Fatalf("a new root is %s, want open", got)
	}
	return e
}

func TestStateAckAndNackCountOnlyFromTo(t *testing.T) {
	for _, k := range []bus.MsgKind{bus.MsgAck, bus.MsgNack} {
		e := rootAtoB(t)
		e.send(t, crewTok, short(k, "c", "aa-1@1", "not mine")) // a third session
		e.send(t, crewTok, short(k, "a", "aa-1@1", "my own"))   // the sender
		if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
			t.Errorf("%s from a session that is not the to: state = %s, want open", k, got)
		}
		e.send(t, crewTok, short(k, "b", "aa-1@1", "got it"))
		if got := e.state(t, "aa-1"); got != bus.StateRootAcked {
			t.Errorf("%s from the to: state = %s, want acked", k, got)
		}
	}
}

func TestStateDoneCountsOnlyFromTo(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgDone, "c", "aa-1@1", "x"))
	e.send(t, crewTok, short(bus.MsgDone, "a", "aa-1@1", "the sender cannot close it")) // not the to
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("done from a non-to: %s, want open", got)
	}
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "ok"))
	e.send(t, crewTok, short(bus.MsgDone, "b", "aa-1@1", "finished"))
	if got := e.state(t, "aa-1"); got != bus.StateRootDone {
		t.Errorf("done from the to: %s, want done", got)
	}
}

func TestStateSenderWhoIsAlsoTheToCanClose(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "a"))
	e.send(t, crewTok, short(bus.MsgDone, "a", "aa-1@1", "done by myself"))
	if got := e.state(t, "aa-1"); got != bus.StateRootDone {
		t.Errorf("state = %s, want done", got)
	}
}

func TestStateSenderClosesOnlyByRevokeOrHigherRev(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgRevoke, "b", "aa-1@1", "the to cannot revoke"))
	e.send(t, crewTok, short(bus.MsgRevoke, "c", "aa-1@1", "nor a stranger"))
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("revoke from a non-sender: %s, want open", got)
	}
	e.send(t, crewTok, short(bus.MsgRevoke, "a", "aa-1@1", "withdrawn"))
	if got := e.state(t, "aa-1"); got != bus.StateRootRevoked {
		t.Errorf("revoke from the sender: %s, want revoked", got)
	}
}

func TestStateIsTerminalOnceDoneOrRevoked(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgDone, "b", "aa-1@1", "x"))
	e.send(t, crewTok, short(bus.MsgRevoke, "a", "aa-1@1", "too late"))
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "late ack"))
	if got := e.state(t, "aa-1"); got != bus.StateRootDone {
		t.Errorf("revoke after done: %s, want done", got)
	}
	e.send(t, crewTok, task("a", "aa-2", "b"))
	e.send(t, crewTok, short(bus.MsgRevoke, "a", "aa-2@1", "x"))
	e.send(t, crewTok, short(bus.MsgDone, "b", "aa-2@1", "x"))
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-2@1", "x"))
	if got := e.state(t, "aa-2"); got != bus.StateRootRevoked {
		t.Errorf("done after revoke: %s, want revoked", got)
	}
}

// A blocked counts like an ack, only from the root's to (design 8, PROTOCOL 5.1a).
func TestStateBlockedFromTheToCountsAsAckedAndFromAnyoneElseDoesNot(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgBlocked, "c", "aa-1@1", "not mine"))
	e.send(t, crewTok, short(bus.MsgBlocked, "a", "aa-1@1", "the sender"))
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("blocked from a session that is not the to: %s, want open", got)
	}
	e.send(t, crewTok, short(bus.MsgBlocked, "b", "aa-1@1", "waiting on a ruling"))
	if got := e.state(t, "aa-1"); got != bus.StateRootAcked {
		t.Errorf("blocked from the to: %s, want acked", got)
	}
}

func TestStateAckedStaysAckedOnAnotherAckAndBlocked(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "one"))
	e.send(t, crewTok, short(bus.MsgBlocked, "b", "aa-1@1", "still waiting"))
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "two"))
	if got := e.state(t, "aa-1"); got != bus.StateRootAcked {
		t.Errorf("state = %s, want acked", got)
	}
}

func TestStateCountsOnlyTheCurrentRev(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgDone, "b", "aa-1@1", "x"))
	m := task("a", "aa-1", "b")
	m.Rev, m.Body = 2, "new words"
	e.send(t, crewTok, m)
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("a new rev: %s, want open: the done named rev 1", got)
	}
	e.send(t, crewTok, short(bus.MsgDone, "b", "aa-1@1", "a stale rev's done is stored, not counted"))
	e.send(t, crewTok, short(bus.MsgRevoke, "a", "aa-1@1", "stale"))
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("a done and a revoke naming rev 1: %s, want open", got)
	}
	e.send(t, crewTok, short(bus.MsgDone, "b", "aa-1@2", "x"))
	if got := e.state(t, "aa-1"); got != bus.StateRootDone {
		t.Errorf("done naming rev 2: %s, want done", got)
	}
}

func TestStateIsAttributedToByNotWriter(t *testing.T) {
	e := rootAtoB(t)
	m := short(bus.MsgDone, "c", "aa-1@1", "relayed")
	m.By, m.Via = "b", "c" // b's done, relayed by c
	e.send(t, crewTok, m)
	if got := e.state(t, "aa-1"); got != bus.StateRootDone {
		t.Errorf("a done by=b via=c: %s, want done (it counts as b's)", got)
	}
	e = rootAtoB(t)
	m = short(bus.MsgDone, "b", "aa-1@1", "forged")
	m.By, m.Via = "c", "b" // c's done relayed by the to: c is not the to
	e.send(t, crewTok, m)
	if got := e.state(t, "aa-1"); got != bus.StateRootOpen {
		t.Errorf("a done by=c via=b: %s, want open", got)
	}
}

func TestStateIsStoredNotRecomputed(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "x"))
	th := e.threads(t, crewTok, "aa-1", "")[0]
	if th.Root.State != bus.StateRootAcked || th.State != bus.StateRootAcked {
		t.Errorf("root.State = %s, thread.State = %s, want acked", th.Root.State, th.State)
	}
}

func TestStateSupersededIsStoredOnTheOldRev(t *testing.T) {
	e := rootAtoB(t)
	m := task("a", "aa-1", "b")
	m.Rev, m.Body = 2, "again"
	e.send(t, crewTok, m)
	old, err := e.revision(t, "aa-1", 1)
	if err != nil || old.State != bus.StateRootSuperseded {
		t.Errorf("rev 1 = %+v, %v, want superseded", old, err)
	}
	cur, _ := e.revision(t, "aa-1", 2)
	if cur.State != bus.StateRootOpen {
		t.Errorf("rev 2 = %+v, want open", cur)
	}
}
