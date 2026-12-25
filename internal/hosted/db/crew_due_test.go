package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// dueRoot is a task root in crew from writer a to b, due at t0+1h (so overdue for dueCutoff).
func dueRoot(crew, writer, id string, rev int, change func(*bus.CrewMessage)) bus.CrewMessage {
	m := cmsg(crew, writer, id, rev, bus.MsgTask)
	if change != nil {
		change(&m)
	}
	return m
}

var dueCutoff = t0.Add(2 * time.Hour)

func TestCrewOverdueListsOnlyOpenOverdueTasksAndAsks(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, dueRoot("crew", "a", "aa-1", 1, nil))                                                        // overdue task
	put(t, d, dueRoot("other", "x", "xx-1", 1, func(m *bus.CrewMessage) { m.Kind = bus.MsgAsk }))          // overdue ask, another crew
	put(t, d, dueRoot("crew", "a", "aa-2", 1, func(m *bus.CrewMessage) { m.Due = t0.Add(3 * time.Hour) })) // not yet due
	put(t, d, dueRoot("crew", "a", "aa-3", 1, func(m *bus.CrewMessage) { m.Due = time.Time{} }))           // no due
	put(t, d, dueRoot("crew", "a", "aa-4", 1, func(m *bus.CrewMessage) { m.Kind = bus.MsgAnswer }))        // answer
	put(t, d, dueRoot("crew", "a", "aa-5", 1, func(m *bus.CrewMessage) { m.Kind = bus.MsgInfo }))          // info
	put(t, d, dueRoot("crew", "a", "aa-6", 1, func(m *bus.CrewMessage) { m.Needs = "owner" }))             // needs owner
	put(t, d, dueRoot("crew", "a", "aa-7", 1, func(m *bus.CrewMessage) { m.To = "a" }))                    // to its own author
	put(t, d, dueRoot("crew", "a", "aa-8", 1, nil))                                                        // an older rev, still open
	put(t, d, dueRoot("crew", "a", "aa-8", 2, func(m *bus.CrewMessage) { m.Due = t0.Add(3 * time.Hour) })) // its newer rev is not due
	put(t, d, dueRoot("crew", "a", "aa-9", 1, func(m *bus.CrewMessage) { m.State = bus.StateRootDone }))   // not open
	tx(t, d, func(x bus.Tx) error {
		got, err := x.CrewOverdue(dueCutoff, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, m := range got {
			ids = append(ids, m.Crew+"/"+m.ID)
		}
		eqs(t, "overdue roots, oldest seq first, across crews", ids, []string{"crew/aa-1", "other/xx-1"})
		if len(got) == 2 {
			eqs(t, "the root's fields", []any{got[0].Seq, got[0].Rev, got[0].To, got[0].Writer, got[0].State},
				[]any{int64(1), 1, "b", "a", bus.StateRootOpen})
		}
		none, err := x.CrewOverdue(t0, time.Time{})
		eqs(t, "overdue before any due", []any{len(none), err}, []any{0, nil})
		return nil
	})
}

func TestCrewOverdueQueryPlanUsesTheDueIndex(t *testing.T) {
	d, _ := openTemp(t)
	plan, err := d.OverduePlan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(plan, "\n")
	if !strings.Contains(all, "SEARCH crew_messages USING INDEX crew_messages_due") {
		t.Errorf("plan does not search the due index:\n%s", all)
	}
	if strings.Contains(all, "SCAN crew_messages") {
		t.Errorf("plan scans crew_messages:\n%s", all)
	}
}

func TestCrewOverdueSkipsALineToItsOwnAuthorNotItsWriter(t *testing.T) {
	d, _ := openTemp(t)
	relayed := func(id, by, to string) {
		put(t, d, dueRoot("crew", "a", id, 1, func(m *bus.CrewMessage) { m.By, m.Via, m.To = by, "a", to }))
	}
	relayed("aa-1", "b", "b") // relayed to its own author
	relayed("aa-2", "c", "a") // relayed to the relay, for another author
	tx(t, d, func(x bus.Tx) error {
		got, err := x.CrewOverdue(dueCutoff, time.Time{})
		var ids []string
		for _, m := range got {
			ids = append(ids, m.Crew+"/"+m.ID)
		}
		eqs(t, "overdue relayed roots", []any{ids, err}, []any{[]string{"crew/aa-2"}, nil})
		return nil
	})
}

func TestCrewRepliedByNeedsAMessageFromTheAuthorNamingTheRev(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, dueRoot("crew", "a", "aa-1", 1, nil))
	reply := func(writer, re string) {
		m := cmsg("crew", writer, "", 0, bus.MsgAck)
		m.Re = re
		put(t, d, m)
	}
	reply("b", "aa-1@1")
	reply("c", "aa-1@1")
	reply("b", "aa-2@1") // another root
	reply("d", "aa-1@2")
	reply("e", "aa-1@11")
	tx(t, d, func(x bus.Tx) error {
		for _, c := range []struct {
			name, crew, id string
			rev            int
			writer         string
			want           bool
		}{
			{"a reply to the rev", "crew", "aa-1", 1, "b", true},
			{"another writer's reply", "crew", "aa-1", 1, "c", true},
			{"a reply to rev 1 asked for rev 2", "crew", "aa-1", 2, "b", false},
			{"a reply to rev 2 asked for rev 2", "crew", "aa-1", 2, "d", true},
			{"a reply to rev 2 asked for rev 1", "crew", "aa-1", 1, "d", false},
			{"a reply to rev 1 asked for rev 11", "crew", "aa-1", 11, "b", false},
			{"a reply to rev 11 asked for rev 11", "crew", "aa-1", 11, "e", true},
			{"a reply to rev 11 asked for rev 1", "crew", "aa-1", 1, "e", false},
			{"a writer that never replied", "crew", "aa-1", 1, "z", false},
			{"a reply to another root", "crew", "aa-3", 1, "b", false},
			{"another crew", "other", "aa-1", 1, "b", false},
		} {
			got, err := x.CrewRepliedBy(c.crew, c.id, c.rev, c.writer)
			eqs(t, c.name, []any{got, err}, []any{c.want, nil})
		}
		return nil
	})
}

func TestCrewOverdueKeepsDueFromNotBeforeUpToBeforeExclusive(t *testing.T) {
	d, _ := openTemp(t)
	for i, due := range []time.Duration{1, 2, 3, 4} {
		put(t, d, dueRoot("crew", "a", []string{"aa-1", "aa-2", "aa-3", "aa-4"}[i], 1,
			func(m *bus.CrewMessage) { m.Due = t0.Add(due * time.Hour) }))
	}
	tx(t, d, func(x bus.Tx) error {
		for _, c := range []struct {
			name              string
			before, notBefore time.Time
			want              []string
		}{
			{"due == notBefore is kept, due == before is not", t0.Add(4 * time.Hour), t0.Add(2 * time.Hour), []string{"crew/aa-2", "crew/aa-3"}},
			{"due just under notBefore is dropped", t0.Add(4 * time.Hour), t0.Add(2*time.Hour + time.Nanosecond), []string{"crew/aa-3"}},
			{"due just under before is kept", t0.Add(3*time.Hour + time.Nanosecond), t0.Add(3 * time.Hour), []string{"crew/aa-3"}},
			{"an empty window", t0.Add(2 * time.Hour), t0.Add(2 * time.Hour), nil},
		} {
			got, err := x.CrewOverdue(c.before, c.notBefore)
			var ids []string
			for _, m := range got {
				ids = append(ids, m.Crew+"/"+m.ID)
			}
			eqs(t, c.name, []any{ids, err}, []any{c.want, nil})
		}
		return nil
	})
}

func TestCrewRepliedByMatchesTheAuthorNotTheRelayingWriter(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, dueRoot("crew", "a", "aa-1", 1, nil)) // seq 1
	put(t, d, dueRoot("crew", "a", "aa-2", 1, nil)) // seq 2
	relay := func(writer, by, re string) {
		m := cmsg("crew", writer, "", 0, bus.MsgAck)
		m.Re, m.By, m.Via = re, by, writer
		put(t, d, m)
	}
	relay("r", "c", "aa-1@1") // r relays c's reply
	relay("c", "x", "aa-2@1") // c relays x's reply
	tx(t, d, func(x bus.Tx) error {
		for _, c := range []struct {
			name, id, who string
			want          bool
		}{
			{"the author of a relayed reply", "aa-1", "c", true},
			{"the relaying writer of that reply", "aa-1", "r", false},
			{"the writer who relayed another's reply", "aa-2", "c", false},
			{"the author of the reply a writer relayed", "aa-2", "x", true},
		} {
			got, err := x.CrewRepliedBy("crew", c.id, 1, c.who)
			eqs(t, c.name, []any{got, err}, []any{c.want, nil})
		}
		return nil
	})
}

// A proven writer's word counts only as its own: what it relays for another is not that author's
// reply.
func TestCrewRepliedByIgnoresAProvenWritersRelay(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, dueRoot("crew", "a", "aa-1", 1, nil)) // seq 1
	put(t, d, dueRoot("crew", "a", "aa-2", 1, nil)) // seq 2
	proven := func(writer, by, via, re string) {
		m := cmsg("crew", writer, "", 0, bus.MsgAck)
		m.Re, m.By, m.Via, m.WriterVerified = re, by, via, true
		put(t, d, m)
	}
	proven("r", "c", "r", "aa-1@1") // r relays c's reply
	proven("c", "c", "", "aa-2@1")  // c replies itself
	tx(t, d, func(x bus.Tx) error {
		got, err := x.CrewRepliedBy("crew", "aa-1", 1, "c")
		eqs(t, "a reply a proven writer relayed", []any{got, err}, []any{false, nil})
		got, err = x.CrewRepliedBy("crew", "aa-2", 1, "c")
		eqs(t, "a proven writer's own reply", []any{got, err}, []any{true, nil})
		return nil
	})
}

func TestCrewLeadsListsOnlyLeadsSorted(t *testing.T) {
	d, _ := openTemp(t)
	seedRegistry(t, d)
	for _, r := range []bus.Registered{reg("m", "crew", "mm", bus.RoleLead), reg("c", "crew", "cc", bus.RoleMember)} {
		if err := d.SetRegistry(r); err != nil {
			t.Fatal(err)
		}
	}
	tx(t, d, func(x bus.Tx) error {
		got, err := x.CrewLeads("crew")
		eqs(t, "leads of crew", []any{got, err}, []any{[]string{"a", "m"}, nil})
		got, err = x.CrewLeads("other")
		eqs(t, "leads of other", []any{got, err}, []any{[]string{"x"}, nil})
		got, err = x.CrewLeads("nobody")
		eqs(t, "leads of an unknown crew", []any{len(got), err}, []any{0, nil})
		return nil
	})
}

func TestCrewDueNudgeIsOncePerRootRevAndRecipient(t *testing.T) {
	d, _ := openTemp(t)
	tx(t, d, func(x bus.Tx) error {
		n1, fresh, err := x.CrewDueNudge("crew", "aa-1", 1, "b", t0)
		eqs(t, "the first nudge", []any{n1 > 0, fresh, err}, []any{true, true, nil})
		n, fresh, err := x.CrewDueNudge("crew", "aa-1", 1, "b", t0.Add(time.Hour))
		eqs(t, "the same nudge again", []any{n, fresh, err}, []any{int64(0), false, nil})
		for _, c := range []struct {
			name, crew, id string
			rev            int
			to             string
		}{
			{"another recipient", "crew", "aa-1", 1, "a"},
			{"another rev", "crew", "aa-1", 2, "b"},
			{"another id", "crew", "aa-2", 1, "b"},
			{"another crew", "other", "aa-1", 1, "b"},
		} {
			n, fresh, err := x.CrewDueNudge(c.crew, c.id, c.rev, c.to, t0)
			eqs(t, c.name, []any{n > 0 && n != n1, fresh, err}, []any{true, true, nil})
		}
		return nil
	})
}

func TestCrewDueNudgedFindsOnlyTheRecordedNudge(t *testing.T) {
	d, _ := openTemp(t)
	tx(t, d, func(x bus.Tx) error {
		got, err := x.CrewDueNudged("crew", "aa-1", 1, "b")
		eqs(t, "before the nudge is recorded", []any{got, err}, []any{false, nil})
		_, fresh, err := x.CrewDueNudge("crew", "aa-1", 1, "b", t0)
		eqs(t, "recording the nudge", []any{fresh, err}, []any{true, nil})
		for _, c := range []struct {
			name, crew, id string
			rev            int
			to             string
			want           bool
		}{
			{"the recorded nudge", "crew", "aa-1", 1, "b", true},
			{"another recipient", "crew", "aa-1", 1, "a", false},
			{"another rev", "crew", "aa-1", 2, "b", false},
			{"another id", "crew", "aa-2", 1, "b", false},
			{"another crew", "other", "aa-1", 1, "b", false},
		} {
			got, err := x.CrewDueNudged(c.crew, c.id, c.rev, c.to)
			eqs(t, c.name, []any{got, err}, []any{c.want, nil})
		}
		return nil
	})
}

func TestCrewDueQueriesReportStoreFailures(t *testing.T) {
	d, path := openTemp(t)
	rawExec(t, path, "DROP TABLE crew_due_nudges", "DROP TABLE crew_registry", "DROP TABLE crew_messages")
	calls := map[string]func(x bus.Tx) error{
		"CrewOverdue":   func(x bus.Tx) error { _, err := x.CrewOverdue(dueCutoff, time.Time{}); return err },
		"CrewRepliedBy": func(x bus.Tx) error { _, err := x.CrewRepliedBy("crew", "aa-1", 1, "b"); return err },
		"CrewLeads":     func(x bus.Tx) error { _, err := x.CrewLeads("crew"); return err },
		"CrewDueNudge":  func(x bus.Tx) error { _, _, err := x.CrewDueNudge("crew", "aa-1", 1, "b", t0); return err },
		"CrewDueNudged": func(x bus.Tx) error { _, err := x.CrewDueNudged("crew", "aa-1", 1, "b"); return err },
	}
	for name, call := range calls {
		if err := d.Tx(context.Background(), call); err == nil {
			t.Errorf("%s on a missing table: no error", name)
		}
	}
}
