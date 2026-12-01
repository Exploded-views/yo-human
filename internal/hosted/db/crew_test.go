package db_test

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
	_ "modernc.org/sqlite"
)

func reg(session, crew, prefix string, role bus.Role) bus.Registered {
	return bus.Registered{Session: session, Crew: crew, Prefix: prefix, Role: role}
}

// eqs fails the test unless got and want are deeply equal.
func eqs(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s = %+v, want %+v", what, got, want)
	}
}

func seedRegistry(t *testing.T, d *db.DB) {
	t.Helper()
	for _, r := range []bus.Registered{reg("b", "crew", "bb", bus.RoleMember), reg("a", "crew", "aa", bus.RoleLead), reg("x", "other", "xx", bus.RoleLead)} {
		if err := d.SetRegistry(r); err != nil {
			t.Fatalf("SetRegistry %v: %v", r, err)
		}
	}
}

func TestRegistrySetAndList(t *testing.T) {
	d, _ := openTemp(t)
	seedRegistry(t, d)
	got, err := d.ListRegistry()
	eqs(t, "ListRegistry in session order", []any{got, err},
		[]any{[]bus.Registered{reg("a", "crew", "aa", bus.RoleLead), reg("b", "crew", "bb", bus.RoleMember), reg("x", "other", "xx", bus.RoleLead)}, nil})
}

func TestRegistrySetRefusals(t *testing.T) {
	d, _ := openTemp(t)
	seedRegistry(t, d)
	for _, c := range []struct {
		name string
		r    bus.Registered
		want error
	}{
		{"a prefix owned by another session", reg("c", "crew", "aa", bus.RoleMember), db.ErrPrefixTaken},
		{"a prefix owned in another crew", reg("c", "other", "bb", bus.RoleMember), db.ErrPrefixTaken},
		{"a session moved to another crew", reg("a", "other", "aa", bus.RoleLead), db.ErrSessionFixed},
		{"a session with another prefix", reg("a", "crew", "az", bus.RoleLead), db.ErrSessionFixed},
	} {
		if err := d.SetRegistry(c.r); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	got, _ := d.ListRegistry()
	eqs(t, "the registry after the refusals", len(got), 3)
}

func TestRegistrySetMayChangeARoleAndRepeat(t *testing.T) {
	d, _ := openTemp(t)
	seedRegistry(t, d)
	for range 2 {
		if err := d.SetRegistry(reg("a", "crew", "aa", bus.RoleMember)); err != nil {
			t.Errorf("changing a role: %v", err)
		}
	}
	got, _ := d.ListRegistry()
	eqs(t, "a's role after the change", []any{got[0].Role, len(got)}, []any{bus.RoleMember, 3})
}

func TestRegisteredLooksUpASession(t *testing.T) {
	d, _ := openTemp(t)
	if err := d.SetRegistry(reg("a", "crew", "aa", bus.RoleLead)); err != nil {
		t.Fatal(err)
	}
	tx(t, d, func(x bus.Tx) error {
		r, found, err := x.Registered("a")
		eqs(t, "Registered(a)", []any{r, found, err}, []any{reg("a", "crew", "aa", bus.RoleLead), true, nil})
		_, found, err = x.Registered("zz")
		eqs(t, "Registered(zz)", []any{found, err}, []any{false, nil})
		return nil
	})
}

func cmsg(crew, writer, id string, rev int, kind bus.MsgKind) bus.CrewMessage {
	m := bus.CrewMessage{Crew: crew, Writer: writer, ID: id, Rev: rev, Kind: kind, To: "b", Scope: "s", Needs: "none",
		By: writer, Body: "body", Detail: "line1\nline2", Created: t0, Due: t0.Add(time.Hour), Eta: t0.Add(2 * time.Hour)}
	if id != "" {
		m.State = bus.StateRootOpen
	}
	return m
}

func put(t *testing.T, d *db.DB, m bus.CrewMessage) int64 {
	t.Helper()
	var seq int64
	tx(t, d, func(x bus.Tx) (err error) { seq, err = x.CrewInsert(m); return err })
	return seq
}

func TestCrewMessagesRoundTrip(t *testing.T) {
	d, _ := openTemp(t)
	m := cmsg("crew", "a", "aa-1", 1, bus.MsgTask)
	m.Re, m.Dep, m.Sup, m.Model, m.Class, m.Via = "bb-1@1", "r-1@1", "bb-2@1", "opus", "G", "a"
	m.Seq = put(t, d, m)
	put(t, d, cmsg("crew", "a", "aa-1", 2, bus.MsgTask))
	tx(t, d, func(x bus.Tx) error {
		got, found, err := x.CrewAt("crew", "aa-1", 1)
		eqs(t, "CrewAt", []any{got, found, err}, []any{m, true, nil})
		for _, miss := range [][2]any{{"crew", 3}, {"other", 1}} {
			_, found, _ := x.CrewAt(miss[0].(string), "aa-1", miss[1].(int))
			eqs(t, "CrewAt of a missing rev or another crew", found, false)
		}
		latest, found, err := x.CrewLatest("crew", "aa-1")
		eqs(t, "CrewLatest", []any{latest.Rev, found, err}, []any{2, true, nil})
		_, found, _ = x.CrewLatest("other", "aa-1")
		eqs(t, "CrewLatest of another crew", found, false)
		n, err := x.CrewLastSeq("crew")
		eqs(t, "CrewLastSeq", []any{n, err}, []any{m.Seq + 1, nil})
		n, err = x.CrewLastSeq("other")
		eqs(t, "CrewLastSeq of another crew", []any{n, err}, []any{int64(0), nil})
		return nil
	})
}

func TestCrewRootIsUniquePerIDAndRev(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, cmsg("crew", "a", "aa-1", 1, bus.MsgTask))
	err := d.Tx(context.Background(), func(x bus.Tx) error { _, err := x.CrewInsert(cmsg("crew", "a", "aa-1", 1, bus.MsgTask)); return err })
	if !db.IsConflict(err) {
		t.Errorf("a second (id, rev): %v", err)
	}
	put(t, d, cmsg("crew", "a", "", 0, bus.MsgAck)) // short rows are not unique
	put(t, d, cmsg("crew", "a", "", 0, bus.MsgAck))
}

func TestCrewSetStateChangesOnlyState(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, cmsg("crew", "a", "aa-1", 1, bus.MsgTask))
	put(t, d, cmsg("crew", "a", "aa-1", 2, bus.MsgTask))
	tx(t, d, func(x bus.Tx) error {
		if err := x.CrewSetState("crew", "aa-1", 1, bus.StateRootSuperseded); err != nil {
			t.Fatal(err)
		}
		one, _, _ := x.CrewAt("crew", "aa-1", 1)
		two, _, _ := x.CrewAt("crew", "aa-1", 2)
		eqs(t, "states and body", []any{one.State, two.State, one.Body}, []any{bus.StateRootSuperseded, bus.StateRootOpen, "body"})
		for _, c := range [][2]string{{"crew", "aa-9"}, {"other", "aa-1"}} {
			eqs(t, "a missing or foreign root", errors.Is(x.CrewSetState(c[0], c[1], 1, bus.StateRootDone), bus.ErrNotFound), true)
		}
		return nil
	})
}

func TestCrewMessagesAreAppendOnly(t *testing.T) {
	d, path := openTemp(t)
	put(t, d, cmsg("crew", "a", "aa-1", 1, bus.MsgTask))
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	for _, q := range []string{
		"UPDATE crew_messages SET body = 'changed'",
		"UPDATE crew_messages SET crew = 'other'",
		"UPDATE crew_messages SET to_session = 'c'",
		"DELETE FROM crew_messages",
	} {
		if _, err := raw.Exec(q); err == nil {
			t.Errorf("%q succeeded", q)
		}
	}
	if _, err := raw.Exec("UPDATE crew_messages SET state = 'done'"); err != nil {
		t.Errorf("a state change: %v", err)
	}
}

func TestCrewLatestShortIsKeyed(t *testing.T) {
	d, _ := openTemp(t)
	a := cmsg("crew", "b", "", 0, bus.MsgAck)
	a.Re, a.Body = "aa-1@1", "first"
	put(t, d, a)
	a.Body = "second"
	second := put(t, d, a)
	other := a
	other.Writer, other.Body = "c", "other writer"
	put(t, d, other)
	tx(t, d, func(x bus.Tx) error {
		got, found, err := x.CrewLatestShort("crew", "b", bus.MsgAck, "aa-1@1")
		eqs(t, "CrewLatestShort", []any{got.Seq, got.Body, found, err}, []any{second, "second", true, nil})
		for _, miss := range []struct {
			c, w, re string
			k        bus.MsgKind
		}{{"other", "b", "aa-1@1", bus.MsgAck}, {"crew", "b", "aa-1@1", bus.MsgDone}, {"crew", "b", "aa-1@2", bus.MsgAck}, {"crew", "a", "aa-1@1", bus.MsgAck}} {
			_, found, _ := x.CrewLatestShort(miss.c, miss.w, miss.k, miss.re)
			eqs(t, "CrewLatestShort of another key", found, false)
		}
		return nil
	})
}

// seedThread: a task aa-1 from a to b, b's ack of it, an info aa-2 from a to c in another scope,
// and another crew's task xx-1 to a session that is also named b.
func seedThread(t *testing.T, d *db.DB) {
	t.Helper()
	put(t, d, cmsg("crew", "a", "aa-1", 1, bus.MsgTask))
	ack := cmsg("crew", "b", "", 0, bus.MsgAck)
	ack.Re, ack.To = "aa-1@1", "a"
	put(t, d, ack)
	other := cmsg("crew", "a", "aa-2", 1, bus.MsgInfo)
	other.To, other.Scope = "c", "other-scope"
	put(t, d, other)
	foreign := cmsg("other", "x", "xx-1", 1, bus.MsgTask)
	foreign.To = "b"
	put(t, d, foreign)
}

func TestCrewInboxListsAReadersMessages(t *testing.T) {
	d, _ := openTemp(t)
	seedThread(t, d)
	for _, c := range []struct {
		name string
		r    bus.InboxRead
		want []string
	}{
		{"b", bus.InboxRead{Crew: "crew", Reader: "b"}, []string{"aa-1atask"}},
		{"a: the reply in its thread", bus.InboxRead{Crew: "crew", Reader: "a"}, []string{"back"}},
		{"after the first seq", bus.InboxRead{Crew: "crew", Reader: "b", After: 1}, nil},
		{"a kind filter", bus.InboxRead{Crew: "crew", Reader: "b", Kinds: []bus.MsgKind{bus.MsgInfo}}, nil},
		{"scope and kinds", bus.InboxRead{Crew: "crew", Reader: "c", Scope: "other-scope", Kinds: []bus.MsgKind{bus.MsgInfo, bus.MsgTask}}, []string{"aa-2ainfo"}},
		{"another scope", bus.InboxRead{Crew: "crew", Reader: "c", Scope: "s"}, nil},
		{"the other crew's b", bus.InboxRead{Crew: "other", Reader: "b"}, []string{"xx-1xtask"}},
		{"limit zero", bus.InboxRead{Crew: "crew", Reader: "c"}, nil},
	} {
		c.r.Limit, c.r.Scan = 10, 1000
		if c.name == "limit zero" {
			c.r.Limit = 0
		}
		tx(t, d, func(x bus.Tx) error {
			page, err := x.CrewInbox(c.r)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, m := range page.Messages {
				ids = append(ids, m.ID+m.Writer+string(m.Kind))
			}
			eqs(t, c.name, ids, c.want)
			return nil
		})
	}
}

// TestCrewInboxScanIsBounded: a read looks at no more than Scan of the crew's messages, and says
// how far it got, so a reader with nothing in a long history is not scanned from the start each time.
func TestCrewInboxScanIsBounded(t *testing.T) {
	d, _ := openTemp(t)
	for i := range 5 { // seqs 1 to 5, to c
		m := cmsg("crew", "a", "aa-"+string(rune('1'+i)), 1, bus.MsgInfo)
		m.To = "c"
		put(t, d, m)
	}
	put(t, d, cmsg("crew", "a", "aa-6", 1, bus.MsgInfo)) // seq 6, to b
	for _, c := range []struct {
		name, to    string
		scan, limit int
		hit         bool
		through     int64
		capped      bool
	}{
		{"cap before the match", "b", 3, 10, false, 3, true},
		{"cap exactly at the end", "z", 6, 10, false, 6, true},
		{"a short history", "z", 10, 10, false, 6, false},
		{"the match inside the cap", "b", 10, 10, true, 6, false},
		{"a full page ends at its last match", "c", 10, 1, true, 1, false},
	} {
		tx(t, d, func(x bus.Tx) error {
			page, err := x.CrewInbox(bus.InboxRead{Crew: "crew", Reader: c.to, Limit: c.limit, Scan: c.scan})
			eqs(t, c.name, []any{len(page.Messages) > 0, page.Through, page.Capped, err}, []any{c.hit, c.through, c.capped, nil})
			return nil
		})
	}
	tx(t, d, func(x bus.Tx) error {
		page, err := x.CrewInbox(bus.InboxRead{Crew: "crew", Reader: "z", After: 6, Limit: 10, Scan: 10})
		eqs(t, "nothing after the newest", []any{len(page.Messages), page.Through, page.Capped, err}, []any{0, int64(6), false, nil})
		return nil
	})
}

// TestCrewInboxQueryPlan pins the shape of the inbox read: the subquery that finds the roots the
// reader wrote must not be correlated with the outer row (SQLite would re-run it for every
// candidate), and it must be answered from the (crew, writer) index, not by scanning the crew.
func TestCrewInboxQueryPlan(t *testing.T) {
	d, _ := openTemp(t)
	plan, err := d.InboxPlan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("inbox query plan:\n%s", strings.Join(plan, "\n"))
	if slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "CORRELATED") }) {
		t.Errorf("the inbox query has a correlated subquery:\n%s", strings.Join(plan, "\n"))
	}
	if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "crew_messages_by_writer (crew=? AND writer=?)") }) {
		t.Errorf("the roots the reader wrote are not found by the (crew, writer) index:\n%s", strings.Join(plan, "\n"))
	}
}

func TestCrewReplyCount(t *testing.T) {
	d, _ := openTemp(t)
	seedThread(t, d)
	tx(t, d, func(x bus.Tx) error {
		n, err := x.CrewReplyCount("crew", "aa-1")
		eqs(t, "CrewReplyCount", []any{n, err}, []any{1, nil})
		n, _ = x.CrewReplyCount("other", "aa-1")
		eqs(t, "CrewReplyCount of another crew", n, 0)
		return nil
	})
}

func TestCrewRepliesAndByScopeStayInTheCrew(t *testing.T) {
	d, _ := openTemp(t)
	seedThread(t, d)
	tx(t, d, func(x bus.Tx) error {
		replies, err := x.CrewReplies("crew", "aa-1", 10)
		eqs(t, "CrewReplies", []any{len(replies), replies[0].Kind, err}, []any{1, bus.MsgAck, nil})
		foreign, _ := x.CrewReplies("other", "aa-1", 10)
		eqs(t, "CrewReplies of another crew", len(foreign), 0)
		roots, err := x.CrewByScope("crew", "s", 10)
		eqs(t, "CrewByScope", []any{len(roots), roots[0].ID, err}, []any{1, "aa-1", nil})
		foreign, _ = x.CrewByScope("other", "other-scope", 10) // a scope only crew's aa-2 has
		eqs(t, "CrewByScope of another crew", len(foreign), 0)
		return nil
	})
}

func TestCrewCursorOnlyRises(t *testing.T) {
	d, _ := openTemp(t)
	tx(t, d, func(x bus.Tx) error {
		n, err := x.CrewCursor("crew", "b", bus.LaneDirect)
		eqs(t, "a new cursor", []any{n, err}, []any{int64(0), nil})
		for _, set := range []struct{ to, want int64 }{{5, 5}, {3, 5}, {9, 9}} {
			if err := x.CrewSetCursor("crew", "b", bus.LaneDirect, set.to); err != nil {
				t.Fatal(err)
			}
			n, _ := x.CrewCursor("crew", "b", bus.LaneDirect)
			eqs(t, "the cursor after setting", n, set.want)
		}
		for _, other := range [][2]string{{"crew", "c"}, {"other", "b"}} {
			n, _ := x.CrewCursor(other[0], other[1], bus.LaneDirect)
			eqs(t, "another reader's or crew's cursor", n, int64(0))
		}
		return nil
	})
}
