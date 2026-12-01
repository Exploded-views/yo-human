package bus_test

import (
	"context"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// A walled swarm carries typed lines only: the crew tools, which take free text, refuse it.
func TestWalledSwarmIsRefusedByEveryCrewTool(t *testing.T) {
	e := newEnvWalled(t, "crew").crews(t)
	ctx := context.Background()
	wantCode(t, e.sendErr(crewTok, task("a", "aa-1", "b")), bus.CodeForbidden)
	wantCode(t, errOf(e.b.CrewInbox(ctx, crewTok, read("b"))), bus.CodeForbidden)
	_, err := e.b.Threads(ctx, crewTok, "aa-1", "")
	wantCode(t, err, bus.CodeForbidden)
	_, err = e.b.Threads(ctx, crewTok, "", "repo#1")
	wantCode(t, err, bus.CodeForbidden)
	e.send(t, otherTok, task("x", "xx-1", "y")) // a crew that is not walled still sends
}

// The reserved authors are checked on the resolved by too: a session registered under a reserved
// name does not get to write as that author.
func TestResolvedByIsCheckedAgainstTheReservedAuthors(t *testing.T) {
	e := newCrews(t)
	for i, name := range []string{"watcher", "owner"} {
		if err := e.d.SetRegistry(bus.Registered{Session: name, Crew: "crew", Prefix: "r" + string(rune('a'+i)), Role: bus.RoleMember}); err != nil {
			t.Fatal(err)
		}
	}
	wantCode(t, e.sendErr(crewTok, task("watcher", "ra-1", "b")), bus.CodeReservedBy)
	wantCode(t, e.sendErr(crewTok, task("owner", "rb-1", "b")), bus.CodeReservedBy)
}

func TestReservedSessionNamesAndPrefixes(t *testing.T) {
	for _, name := range []string{"owner", "owner-script", "watcher", "default", "duet", "human", "fleet", "hub", "crew", "crews", "all"} {
		if !bus.ReservedSession(name) {
			t.Errorf("ReservedSession(%q) = false", name)
		}
	}
	for _, name := range []string{"a", "lead-a", "worker-1"} {
		if bus.ReservedSession(name) {
			t.Errorf("ReservedSession(%q) = true", name)
		}
	}
	for _, p := range []string{"w", "ob", "th"} {
		if !bus.ReservedPrefix(p) {
			t.Errorf("ReservedPrefix(%q) = false", p)
		}
	}
	for _, p := range []string{"aa", "ww", "wa", "lead-a"} {
		if bus.ReservedPrefix(p) {
			t.Errorf("ReservedPrefix(%q) = true", p)
		}
	}
}

// PROTOCOL 5.1's own short line carries needs, class and due: a blocked to the lead on a refusal.
func TestShortKindsMayCarryTheEscalationFields(t *testing.T) {
	e := rootAtoB(t)
	m := short(bus.MsgBlocked, "b", "aa-1@1", "classifier refused the merge")
	m.To, m.Needs, m.Class, m.Due, m.Eta, m.Dep = "a", "owner", "G", later(), later().Add(time.Hour), "r-4@1"
	got := e.send(t, crewTok, m).Message
	same(t, "stored fields", []any{got.To, got.Needs, got.Class, got.Due.Equal(later()), got.Eta.Equal(later().Add(time.Hour)), got.Dep},
		[]any{"a", "owner", "G", true, true, "r-4@1"})
}

func TestRevUpToNineDigitsIsAccepted(t *testing.T) {
	e := newCrews(t)
	m := task("a", "aa-1", "b")
	m.Rev = bus.MaxRev
	e.send(t, crewTok, m)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@999999999", "named by its rev"))
}

// A filtered read returns the cursor it read from as next: acking it cannot skip a message the
// filter hid. To page a filtered read, pass the last message's seq as since.
func TestFilteredReadIsNotAnAckPoint(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, crewTok, info("a", "aa-2", "b"))
	last := e.send(t, crewTok, task("a", "aa-3", "b")).Message.Seq
	q := read("b")
	q.Kinds = []bus.MsgKind{bus.MsgTask}
	got := e.crewInbox(t, crewTok, q)
	same(t, "kinds filter", []any{len(got.Messages), got.Next}, []any{2, int64(0)})
	q = read("b")
	q.Scope = "repo#1"
	same(t, "scope filter", e.crewInbox(t, crewTok, q).Next, int64(0))
	same(t, "no filter", e.crewInbox(t, crewTok, read("b")).Next, last)
	q = read("b")
	q.Kinds = []bus.MsgKind{bus.MsgTask}
	q.Ack = ptr(0)
	same(t, "an ack of that next skips nothing", e.count(t, read("b")), 3)
}

// One inbox read looks at no more than the scan cap of the crew's messages, and next says how far
// it got, so the reader carries on from there.
func TestInboxScanIsBounded(t *testing.T) {
	e := newCrews(t)
	e.b.SetInboxScan(3)
	for _, id := range []string{"aa-1", "aa-2", "aa-3", "aa-4", "aa-5"} {
		e.send(t, crewTok, info("a", id, "b"))
	}
	last := e.send(t, crewTok, info("a", "aa-6", "c")).Message.Seq
	got := e.crewInbox(t, crewTok, read("c"))
	same(t, "the first read, which finds nothing in its 3", []any{len(got.Messages), got.Next}, []any{0, int64(3)})
	q := read("c")
	q.Since = &got.Next
	got = e.crewInbox(t, crewTok, q)
	same(t, "the second read", []any{bodies(got.Messages), got.Next}, []any{[]string{"fyi"}, last})
}

func TestInboxWaitKeepsScanningWithoutSleepingWhileTheScanIsCapped(t *testing.T) {
	e := newCrews(t)
	e.b.SetInboxScan(3)
	for _, id := range []string{"aa-1", "aa-2", "aa-3", "aa-4", "aa-5"} {
		e.send(t, crewTok, info("a", id, "b"))
	}
	last := e.send(t, crewTok, info("a", "aa-6", "c")).Message.Seq
	ft := newFakeTimer(t, e.b)
	q := read("c")
	q.Wait = 10 * time.Second
	got := e.crewInbox(t, crewTok, q)
	same(t, "the wait", []any{len(got.Messages), got.Next, len(ft.started)}, []any{1, last, 0})
	q.Since = &last // nothing newer: now it sleeps, and the timeout carries the cursor it reached
	res := pollInbox(e.b, context.Background(), q)
	ft.waitStarted(t)
	ft.fire <- time.Now()
	r := inboxWithin(t, res, "waiter")
	same(t, "the timed-out wait", []any{r.err, len(r.r.Messages), r.r.Next}, []any{error(nil), 0, last})
}
