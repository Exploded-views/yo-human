package bus_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func TestThreadByIDHoldsTheRootItsRepliesAndItsState(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "got it"))
	reply := info("c", "cc-1", "a")
	reply.Re = "aa-1@1"
	e.send(t, crewTok, reply)
	e.send(t, crewTok, task("a", "aa-2", "b")) // another root
	th := e.threads(t, crewTok, "aa-1", "")
	if len(th) != 1 || th[0].Root.ID != "aa-1" || th[0].State != bus.StateRootAcked ||
		len(th[0].Replies) != 2 || th[0].Replies[0].Kind != bus.MsgAck || th[0].Replies[1].ID != "cc-1" {
		t.Errorf("thread = %+v", th)
	}
}

func TestThreadShowsTheLatestRevAndRepliesToEveryRev(t *testing.T) {
	e := rootAtoB(t)
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "rev 1 ack"))
	m := task("a", "aa-1", "b")
	m.Rev, m.Body = 2, "second words"
	e.send(t, crewTok, m)
	th := e.threads(t, crewTok, "aa-1", "")[0]
	if th.Root.Rev != 2 || th.Root.Body != "second words" || len(th.Replies) != 1 || th.State != bus.StateRootOpen {
		t.Errorf("thread = %+v", th)
	}
}

func TestThreadByScopeListsTheRootsNewestFirst(t *testing.T) {
	e := newCrews(t)
	for i, id := range []string{"aa-1", "aa-2", "aa-3"} {
		m := info("a", id, "b")
		m.Scope = []string{"s1", "s2", "s1"}[i]
		e.send(t, crewTok, m)
	}
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "x"))
	th := e.threads(t, crewTok, "", "s1")
	if len(th) != 2 || th[0].Root.ID != "aa-3" || th[1].Root.ID != "aa-1" || th[1].ReplyCount != 1 || th[1].State != bus.StateRootAcked {
		t.Errorf("threads = %+v", th)
	}
	if got := e.threads(t, crewTok, "", "nothing"); len(got) != 0 {
		t.Errorf("an unused scope has %d threads", len(got))
	}
}

// Listed by scope, a thread carries its reply count and no replies, so one call cannot build a
// response of every thread's every reply; by id it carries both.
func TestThreadByScopeBoundsTheResponse(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, info("a", "aa-1", "b"))
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "x"))
	e.send(t, crewTok, short(bus.MsgBlocked, "c", "aa-1@1", "y"))
	byScope := e.threads(t, crewTok, "", "repo#1")[0]
	same(t, "by scope: replies and count", []int{len(byScope.Replies), byScope.ReplyCount}, []int{0, 2})
	byID := e.threads(t, crewTok, "aa-1", "")[0]
	same(t, "by id: replies and count", []int{len(byID.Replies), byID.ReplyCount}, []int{2, 2})
}

func TestThreadByScopeUsesTheLatestRevsScope(t *testing.T) {
	e := newCrews(t)
	m := info("a", "aa-1", "b")
	m.Scope = "old"
	e.send(t, crewTok, m)
	m.Rev, m.Scope, m.Body = 2, "new", "moved"
	e.send(t, crewTok, m)
	if got := e.threads(t, crewTok, "", "old"); len(got) != 0 {
		t.Errorf("the old scope still lists the root: %+v", got)
	}
	if got := e.threads(t, crewTok, "", "new"); len(got) != 1 {
		t.Errorf("the new scope lists %d roots", len(got))
	}
}

func TestThreadNeedsExactlyOneOfIDAndScope(t *testing.T) {
	e := rootAtoB(t)
	for _, c := range [][2]string{{"", ""}, {"aa-1", "repo#1"}, {"not an id", ""}, {"", "has space"}} {
		_, err := e.b.Threads(context.Background(), crewTok, c[0], c[1])
		wantCode(t, err, bus.CodeInvalid)
	}
	_, err := e.b.Threads(context.Background(), crewTok, "aa-9", "")
	wantCode(t, err, bus.CodeNotFound)
	_, err = e.b.Threads(context.Background(), duet, "aa-1", "")
	wantCode(t, err, bus.CodeForbidden)
}

func TestThreadPageLimits(t *testing.T) {
	e := newCrews(t)
	for i := range bus.MaxThreads + 3 {
		m := info("a", "aa-"+strconv.Itoa(i+1), "b")
		m.Scope = "many"
		e.send(t, crewTok, m)
	}
	if got := e.threads(t, crewTok, "", "many"); len(got) != bus.MaxThreads || got[0].Root.ID != "aa-"+strconv.Itoa(bus.MaxThreads+3) {
		t.Errorf("%d threads, first %s", len(got), got[0].Root.ID)
	}
	for i := range bus.MaxReplies + 2 {
		e.send(t, crewTok, short(bus.MsgBlocked, "b", "aa-1@1", "reason "+strconv.Itoa(i)))
	}
	if got := e.threads(t, crewTok, "aa-1", "")[0].Replies; len(got) != bus.MaxReplies {
		t.Errorf("%d replies, want %d", len(got), bus.MaxReplies)
	}
}
