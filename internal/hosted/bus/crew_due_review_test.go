package bus_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// watcherIn lists the watcher's messages in reader's inbox, from the start.
func (e *env) watcherIn(t *testing.T, reader string) []bus.CrewMessage {
	t.Helper()
	var out []bus.CrewMessage
	for _, m := range e.crewInbox(t, crewTok, bus.InboxQuery{Reader: reader, Since: ptr(0)}).Messages {
		if m.Writer == "watcher" {
			out = append(out, m)
		}
	}
	return out
}

func TestDueSweepNeverNudgesALineOverdueByMoreThanMaxDueAge(t *testing.T) {
	if bus.MaxDueAge != 24*time.Hour {
		t.Fatalf("MaxDueAge = %s, want 24h", bus.MaxDueAge)
	}
	root := task("b", "bb-1", "c")
	for _, tc := range []struct {
		name string
		at   time.Time
		want bool
	}{
		{"one second past the bound", later().Add(dueGrace + bus.MaxDueAge + time.Second), false},
		{"one nanosecond past the bound", later().Add(dueGrace + bus.MaxDueAge + time.Nanosecond), false},
		{"exactly at the bound", later().Add(dueGrace + bus.MaxDueAge), true},
		{"one second inside the bound", later().Add(dueGrace + bus.MaxDueAge - time.Second), true},
	} {
		e := newCrews(t)
		e.send(t, crewTok, root)
		got := e.sweep(t, tc.at)
		if !tc.want {
			if len(got) != 0 {
				t.Fatalf("%s: nudged %v, want none", tc.name, recipients(got))
			}
			continue
		}
		wantNudges(t, tc.name, got, root, "c", "a")
	}
}

func TestDueSweepAnAnswerRelayedForTheAddresseeCounts(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	reply := info("a", "aa-1", "b") // writer a relays c's answer
	reply.Kind, reply.Re, reply.By, reply.Via = bus.MsgAnswer, "bb-1@1", "c", "a"
	e.send(t, crewTok, reply)
	if got := e.sweep(t, pastDue()); len(got) != 0 {
		t.Fatalf("answer by to through a relay: nudged %v, want none", recipients(got))
	}
}

// With a session token only the session's own word counts (see inert): the addressee's own answer
// silences the watcher, and an answer a relays in its name does not.
func TestDueSweepAnAnswerRelayedWithASessionTokenIsNotTheAddresseesReply(t *testing.T) {
	root := task("b", "bb-1", "c")

	e := newCrews(t)
	e.send(t, crewTok, root)
	own := info("c", "cc-1", "b")
	own.Kind, own.Re = bus.MsgAnswer, "bb-1@1"
	e.send(t, tokC, own)
	if got := e.sweep(t, pastDue()); len(got) != 0 {
		t.Fatalf("to's own answer with its session token: nudged %v, want none", recipients(got))
	}

	e = newCrews(t)
	e.send(t, crewTok, root)
	reply := info("a", "aa-1", "b") // writer a relays c's answer
	reply.Kind, reply.Re, reply.By, reply.Via = bus.MsgAnswer, "bb-1@1", "c", "a"
	e.send(t, tokA, reply)
	got := e.sweep(t, pastDue())
	wantNudges(t, "answer relayed with a session token", got, root, "c", "a")
	if got[0].To != "c" || got[1].To != "a" {
		t.Fatalf("nudge order = %q, %q, want c then a", got[0].To, got[1].To)
	}
}

func TestDueNudgeIsNotMarkedVerified(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	sent := e.sweep(t, pastDue())
	if len(sent) == 0 {
		t.Fatal("no nudge sent")
	}
	read := e.watcherIn(t, "c")
	if len(read) != 1 {
		t.Fatalf("c's inbox holds %d watcher messages, want 1", len(read))
	}
	for _, m := range append(sent, read...) {
		if m.WriterVerified {
			t.Errorf("nudge %s to %s reads writer_verified, want false", m.ID, m.To)
		}
	}
}

func TestDueSweepRelayingSomeoneElsesAnswerIsNotTheAddresseesReply(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	reply := info("c", "cc-1", "a") // writer c relays b's words
	reply.Kind, reply.Re, reply.By, reply.Via = bus.MsgAnswer, "bb-1@1", "b", "c"
	e.send(t, crewTok, reply)
	wantNudges(t, "c relayed b's message", e.sweep(t, pastDue()), root, "c", "a")
}

func TestDueSweepToALeadTheExtraCopyGoesToTheRootsAuthorNotItsRelay(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "a") // b relays c's task to the lead a
	root.By, root.Via = "c", "b"
	e.send(t, crewTok, root)
	wantNudges(t, "relayed root to a lead", e.sweep(t, pastDue()), root, "a", "c")
}

func TestDueSweepIgnoresALineRelayedToItsOwnAuthor(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c") // b relays c's task back to c
	root.By, root.Via = "c", "b"
	e.send(t, crewTok, root)
	if got := e.sweep(t, pastDue()); len(got) != 0 {
		t.Fatalf("line relayed to its own author: nudged %v, want none", recipients(got))
	}
}

func TestDueSweepWatchesALineItsRelaySentToItself(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "b") // b relays c's task to itself
	root.By, root.Via = "c", "b"
	e.send(t, crewTok, root)
	got := e.sweep(t, pastDue())
	wantNudges(t, "line relayed to its relay", got, root, "b", "a")
	if got[0].To != "b" || got[1].To != "a" {
		t.Fatalf("nudge order = %q, %q, want b then a", got[0].To, got[1].To)
	}
}

func TestDueNudgesReachOnlyTheirOwnTo(t *testing.T) {
	t.Run("a lead's task to a member", func(t *testing.T) {
		e := newCrews(t)
		root := task("a", "aa-1", "b")
		e.send(t, crewTok, root)
		wantNudges(t, "lead a -> b", e.sweep(t, pastDue()), root, "b", "a")
		for _, reader := range []string{"a", "b"} {
			got := e.watcherIn(t, reader)
			if len(got) != 1 || got[0].To != reader {
				t.Fatalf("%s's inbox holds %+v, want exactly one watcher message, its own", reader, got)
			}
		}
	})
	t.Run("a member's task to a member", func(t *testing.T) {
		e := newCrews(t)
		root := task("b", "bb-1", "c")
		e.send(t, crewTok, root)
		wantNudges(t, "member b -> c", e.sweep(t, pastDue()), root, "c", "a")
		if got := e.watcherIn(t, "b"); len(got) != 0 {
			t.Fatalf("b's inbox holds %+v, want no watcher message: b is not a recipient", got)
		}
	})
}

func TestDueSweepNudgesTheNewRevAfterTheAddresseeAnsweredTheOldOne(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	reply := info("c", "cc-1", "b")
	reply.Kind, reply.Re = bus.MsgAnswer, "bb-1@1"
	e.send(t, crewTok, reply)
	rev2 := task("b", "bb-1", "c")
	rev2.Rev, rev2.Due, rev2.Eta, rev2.Body = 2, later().Add(2*time.Hour), later().Add(3*time.Hour), "new words"
	e.send(t, crewTok, rev2)
	if got := e.sweep(t, later().Add(10*time.Minute)); len(got) != 0 {
		t.Fatalf("rev 1 answered, rev 2 not yet due: nudged %v, want none", recipients(got))
	}
	wantNudges(t, "rev 2 overdue", e.sweep(t, later().Add(2*time.Hour+10*time.Minute)), rev2, "c", "a")
}

// secondRev is b's task bb-1 to c sent again as rev 2, with a later due and other words.
func secondRev() bus.CrewMessage {
	m := task("b", "bb-1", "c")
	m.Rev, m.Due, m.Eta, m.Body = 2, later().Add(2*time.Hour), later().Add(3*time.Hour), "new words"
	return m
}

// answerTo is c's answer to b, naming re.
func answerTo(re string) bus.CrewMessage {
	m := info("c", "cc-1", "b")
	m.Kind, m.Re = bus.MsgAnswer, re
	return m
}

func TestDueSweepALateReplyToAnOldRevIsNoReplyToTheNewOne(t *testing.T) {
	lateInfo := info("c", "cc-1", "b")
	lateInfo.Re = "bb-1@1"
	for _, tc := range []struct {
		name  string
		reply bus.CrewMessage
	}{
		{"ack", short(bus.MsgAck, "c", "bb-1@1", "on it")},
		{"done", short(bus.MsgDone, "c", "bb-1@1", "finished")},
		{"nack", short(bus.MsgNack, "c", "bb-1@1", "no")},
		{"blocked", short(bus.MsgBlocked, "c", "bb-1@1", "waiting")},
		{"answer", answerTo("bb-1@1")},
		{"info", lateInfo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCrews(t)
			e.send(t, crewTok, task("b", "bb-1", "c"))
			rev2 := secondRev()
			e.send(t, crewTok, rev2)
			e.send(t, crewTok, tc.reply)
			wantNudges(t, "late "+tc.name+" of rev 1", e.sweep(t, later().Add(2*time.Hour+10*time.Minute)), rev2, "c", "a")
		})
	}
}

func TestDueSweepAReplyToTheNewRevCounts(t *testing.T) {
	answer := answerTo("bb-1@2")
	lateAck := short(bus.MsgAck, "c", "bb-1@1", "on it")
	for _, tc := range []struct {
		name    string
		replies []bus.CrewMessage
	}{
		{"answer, then the late ack", []bus.CrewMessage{answer, lateAck}},
		{"the late ack, then the answer", []bus.CrewMessage{lateAck, answer}},
	} {
		e := newCrews(t)
		e.send(t, crewTok, task("b", "bb-1", "c"))
		e.send(t, crewTok, secondRev())
		for _, m := range tc.replies {
			e.send(t, crewTok, m)
		}
		if got := e.sweep(t, later().Add(2*time.Hour+10*time.Minute)); len(got) != 0 {
			t.Fatalf("%s: nudged %v, want none", tc.name, recipients(got))
		}
	}
}

func TestDueSweepAMessageThatNamesNoRevIsNoReply(t *testing.T) {
	root := task("b", "bb-1", "c")
	t.Run("an ack of a bare id is refused", func(t *testing.T) {
		e := newCrews(t)
		e.send(t, crewTok, root)
		wantCode(t, e.sendErr(crewTok, short(bus.MsgAck, "c", "bb-1", "on it")), bus.CodeInvalid)
		wantNudges(t, "ack without a rev", e.sweep(t, pastDue()), root, "c", "a")
	})
	t.Run("an info with an empty re", func(t *testing.T) {
		e := newCrews(t)
		e.send(t, crewTok, root)
		e.send(t, crewTok, info("c", "cc-1", "b"))
		if _, err := e.revision(t, "cc-1", 1); err != nil {
			t.Fatalf("the info is not stored: %v", err)
		}
		wantNudges(t, "info that names nothing", e.sweep(t, pastDue()), root, "c", "a")
	})
}

func TestDueSweepNudgeBodyNamesTheRefToReplyToOrAck(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	want := fmt.Sprintf("due %s passed with no reply from %s to %s@%d (%s, %s): reply to or ack %s@%d, or revise its due",
		root.Due.UTC().Format(time.RFC3339), "c", "bb-1", 1, bus.MsgTask, "repo#1", "bb-1", 1)
	got := e.sweep(t, pastDue())
	if len(got) == 0 {
		t.Fatal("no nudge sent")
	}
	for _, m := range got {
		if m.Body != want {
			t.Fatalf("nudge to %s: body %q, want %q", m.To, m.Body, want)
		}
	}
}
