package db_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// crossAsk is a row written in crew "other" by "x" to "b" in crew "crew".
func crossAsk(id string) bus.CrewMessage {
	m := cmsg("other", "x", id, 1, bus.MsgAsk)
	m.To, m.ToCrew, m.Scope = "b", "crew", "cross-scope"
	return m
}

// seedCross: seedThread (seqs 1 to 4), then x's cross-crew ask xx-2 to b (seq 5), then b's answer
// to it, back to x in crew "other" (seq 6).
func seedCross(t *testing.T, d *db.DB) {
	t.Helper()
	seedThread(t, d)
	put(t, d, crossAsk("xx-2"))
	ans := cmsg("crew", "b", "", 0, bus.MsgAnswer)
	ans.Re, ans.To, ans.ToCrew = "xx-2@1", "x", "other"
	put(t, d, ans)
}

// TestCrewCrossRowRoundTrip: a cross-crew row keeps its ToCrew and is found from the writer's crew
// and from the recipient's crew, and from no third crew.
func TestCrewCrossRowRoundTrip(t *testing.T) {
	d, _ := openTemp(t)
	m := crossAsk("xx-2")
	m.Seq = put(t, d, m)
	tx(t, d, func(x bus.Tx) error {
		for _, crew := range []string{"other", "crew"} {
			got, found, err := x.CrewAt(crew, "xx-2", 1)
			eqs(t, "CrewAt from "+crew, []any{got, found, err}, []any{m, true, nil})
			got, found, err = x.CrewLatest(crew, "xx-2")
			eqs(t, "CrewLatest from "+crew, []any{got, found, err}, []any{m, true, nil})
		}
		_, found, _ := x.CrewAt("third", "xx-2", 1)
		eqs(t, "CrewAt from a third crew", found, false)
		_, found, _ = x.CrewLatest("third", "xx-2")
		eqs(t, "CrewLatest from a third crew", found, false)
		return nil
	})
}

// TestCrewCrossInbox: a cross-crew row reaches the recipient's inbox in its own crew, the answer
// reaches the writer in the writer's crew, and nobody else sees either.
func TestCrewCrossInbox(t *testing.T) {
	d, _ := openTemp(t)
	seedCross(t, d)
	for _, c := range []struct {
		name string
		r    bus.InboxRead
		want []string
	}{
		{"b in its crew: the task and the cross ask", bus.InboxRead{Crew: "crew", Reader: "b"}, []string{"aa-1atask", "xx-2xask"}},
		{"x in its crew: only b's answer, never its own rows", bus.InboxRead{Crew: "other", Reader: "x"}, []string{"banswer"}},
		{"b in a third crew", bus.InboxRead{Crew: "third", Reader: "b"}, nil},
		{"y, not addressed, in the writer's crew", bus.InboxRead{Crew: "other", Reader: "y"}, nil},
	} {
		c.r.Limit, c.r.Scan = 10, 1000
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

// TestCrewCrossThreadReads: the replies to a cross-crew root, counted and listed, and the scope
// listing, follow the visibility rule.
func TestCrewCrossThreadReads(t *testing.T) {
	d, _ := openTemp(t)
	seedCross(t, d)
	tx(t, d, func(x bus.Tx) error {
		for _, c := range []struct {
			crew string
			want int
		}{{"other", 1}, {"crew", 1}, {"third", 0}} {
			n, err := x.CrewReplyCount(c.crew, "xx-2")
			eqs(t, "CrewReplyCount from "+c.crew, []any{n, err}, []any{c.want, nil})
			replies, err := x.CrewReplies(c.crew, "xx-2", 10)
			eqs(t, "CrewReplies from "+c.crew, []any{len(replies), err}, []any{c.want, nil})
		}
		roots, err := x.CrewByScope("crew", "cross-scope", 10)
		var ids []string
		for _, r := range roots {
			ids = append(ids, r.ID)
		}
		eqs(t, "CrewByScope from the recipient's crew", []any{ids, err}, []any{[]string{"xx-2"}, nil})
		roots, err = x.CrewByScope("third", "cross-scope", 10)
		eqs(t, "CrewByScope from a third crew", []any{len(roots), err}, []any{0, nil})
		return nil
	})
}

// TestCrewCrossSetState: the recipient's crew may move a cross-crew root's state; a third crew finds
// no such root.
func TestCrewCrossSetState(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, crossAsk("xx-2"))
	tx(t, d, func(x bus.Tx) error {
		eqs(t, "CrewSetState from the recipient's crew", x.CrewSetState("crew", "xx-2", 1, bus.StateRootAcked), nil)
		got, found, err := x.CrewAt("crew", "xx-2", 1)
		eqs(t, "the state after", []any{got.State, found, err}, []any{bus.StateRootAcked, true, nil})
		eqs(t, "CrewSetState from a third crew", errors.Is(x.CrewSetState("third", "xx-2", 1, bus.StateRootDone), bus.ErrNotFound), true)
		return nil
	})
}

// TestCrewCrossLastSeq: the ack ceiling of a crew counts the cross-crew rows addressed to it.
func TestCrewCrossLastSeq(t *testing.T) {
	d, _ := openTemp(t)
	seedThread(t, d) // crew's own rows end at seq 3
	seq := put(t, d, crossAsk("xx-2"))
	tx(t, d, func(x bus.Tx) error {
		n, err := x.CrewLastSeq("crew")
		eqs(t, "CrewLastSeq of the recipient's crew", []any{n, err}, []any{seq, nil})
		n, err = x.CrewLastSeq("third")
		eqs(t, "CrewLastSeq of a third crew", []any{n, err}, []any{int64(0), nil})
		return nil
	})
}

// TestCrewCrossInboxScanCountsCrossRows: cross-crew rows addressed to a crew count in its inbox
// scan window, so the cap can end the look on them.
func TestCrewCrossInboxScanCountsCrossRows(t *testing.T) {
	d, _ := openTemp(t)
	var seqs []int64
	for _, id := range []string{"xx-1", "xx-2", "xx-3"} {
		m := crossAsk(id)
		m.To = "z"
		seqs = append(seqs, put(t, d, m))
	}
	tx(t, d, func(x bus.Tx) error {
		page, err := x.CrewInbox(bus.InboxRead{Crew: "crew", Reader: "y", Limit: 10, Scan: 2})
		eqs(t, "a capped scan over cross rows", []any{len(page.Messages), page.Through, page.Capped, err}, []any{0, seqs[1], true, nil})
		return nil
	})
}

// TestCrewLatestShortStaysInTheWritersCrew: a short message is keyed by its writer, who is always
// in Crew, so the recipient's crew does not find it by that key from the other side.
func TestCrewLatestShortStaysInTheWritersCrew(t *testing.T) {
	d, _ := openTemp(t)
	ack := cmsg("crew", "b", "", 0, bus.MsgAck)
	ack.Re, ack.To, ack.ToCrew = "xx-2@1", "x", "other"
	put(t, d, ack)
	tx(t, d, func(x bus.Tx) error {
		_, found, err := x.CrewLatestShort("crew", "b", bus.MsgAck, "xx-2@1")
		eqs(t, "CrewLatestShort in the writer's crew", []any{found, err}, []any{true, nil})
		_, found, err = x.CrewLatestShort("other", "b", bus.MsgAck, "xx-2@1")
		eqs(t, "CrewLatestShort in the recipient's crew", []any{found, err}, []any{false, nil})
		return nil
	})
}

// TestCrewToCrewIsAppendOnly: to_crew, like the other columns of a row, cannot be updated.
func TestCrewToCrewIsAppendOnly(t *testing.T) {
	d, path := openTemp(t)
	put(t, d, crossAsk("xx-2"))
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	_, err = raw.Exec("UPDATE crew_messages SET to_crew = 'third'")
	if err == nil || !strings.Contains(err.Error(), "crew messages are append-only") {
		t.Errorf("an update of to_crew: %v, want the append-only refusal", err)
	}
}

// TestCrewLatestFollowsTheLatestRevOverall: a root re-addressed inside the writer's crew is, for the
// crew it was first sent to, no longer current: CrewLatest and CrewByScope agree on one rule (the
// highest rev overall, if visible), while CrewAt still reads the rev that crew was sent.
func TestCrewLatestFollowsTheLatestRevOverall(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, crossAsk("xx-2"))
	two := cmsg("other", "x", "xx-2", 2, bus.MsgAsk)
	two.To, two.Scope = "y", "cross-scope"
	put(t, d, two)
	tx(t, d, func(x bus.Tx) error {
		_, found, err := x.CrewLatest("crew", "xx-2")
		eqs(t, "CrewLatest from the crew first sent to", []any{found, err}, []any{false, nil})
		got, found, err := x.CrewAt("crew", "xx-2", 1)
		eqs(t, "CrewAt of the rev that crew was sent", []any{got.Rev, found, err}, []any{1, true, nil})
		roots, err := x.CrewByScope("crew", "cross-scope", 10)
		eqs(t, "CrewByScope from the crew first sent to", []any{len(roots), err}, []any{0, nil})

		latest, found, err := x.CrewLatest("other", "xx-2")
		eqs(t, "CrewLatest from the writer's crew", []any{latest.Rev, found, err}, []any{2, true, nil})
		roots, err = x.CrewByScope("other", "cross-scope", 10)
		var revs []int
		for _, r := range roots {
			revs = append(revs, r.Rev)
		}
		eqs(t, "CrewByScope from the writer's crew", []any{revs, err}, []any{[]int{2}, nil})
		return nil
	})
}

// TestCrewInboxMixedRanges: the inbox merges the crew's own rows and the rows sent into it, and the
// merged result is ordered by seq and cut to the scan window and to the limit.
func TestCrewInboxMixedRanges(t *testing.T) {
	d, _ := openTemp(t)
	for _, id := range []string{"aa-1", "aa-2"} { // seqs 1 and 2: the crew's own rows, to z
		m := cmsg("crew", "a", id, 1, bus.MsgInfo)
		m.To = "z"
		put(t, d, m)
	}
	for _, id := range []string{"xx-1", "xx-2"} { // seqs 3 and 4: sent into the crew, to z
		m := crossAsk(id)
		m.To = "z"
		put(t, d, m)
	}
	seqs := func(p bus.InboxPage) []int64 {
		var out []int64
		for _, m := range p.Messages {
			out = append(out, m.Seq)
		}
		return out
	}
	tx(t, d, func(x bus.Tx) error {
		page, err := x.CrewInbox(bus.InboxRead{Crew: "crew", Reader: "z", Limit: 10, Scan: 2})
		eqs(t, "a scan of two", []any{seqs(page), page.Through, page.Capped, err}, []any{[]int64{1, 2}, int64(2), true, nil})
		page, err = x.CrewInbox(bus.InboxRead{Crew: "crew", Reader: "z", Limit: 3, Scan: 10})
		eqs(t, "a limit of three", []any{seqs(page), page.Through, page.Capped, err}, []any{[]int64{1, 2, 3}, int64(3), false, nil})
		return nil
	})
}

// TestCrewCrossInboxFilters: the kind and scope filters apply to the rows sent into the crew too.
func TestCrewCrossInboxFilters(t *testing.T) {
	d, _ := openTemp(t)
	for _, c := range []struct {
		id, scope string
		kind      bus.MsgKind
	}{
		{"xx-1", "s1", bus.MsgAsk}, {"xx-2", "s1", bus.MsgInfo}, {"xx-3", "s2", bus.MsgAsk}, {"xx-4", "s2", bus.MsgInfo},
	} {
		m := crossAsk(c.id)
		m.To, m.Scope, m.Kind = "z", c.scope, c.kind
		put(t, d, m)
	}
	tx(t, d, func(x bus.Tx) error {
		for _, c := range []struct {
			name string
			r    bus.InboxRead
			want []string
		}{
			{"kinds [info]", bus.InboxRead{Kinds: []bus.MsgKind{bus.MsgInfo}}, []string{"xx-2", "xx-4"}},
			{"scope s2", bus.InboxRead{Scope: "s2"}, []string{"xx-3", "xx-4"}},
		} {
			c.r.Crew, c.r.Reader, c.r.Limit, c.r.Scan = "crew", "z", 10, 1000
			page, err := x.CrewInbox(c.r)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, m := range page.Messages {
				ids = append(ids, m.ID)
			}
			eqs(t, c.name, ids, c.want)
		}
		return nil
	})
}

// TestCrewToCrewNeverEqualsCrew: a row sent "into" its own crew is refused, so the inbox's two
// ranges stay disjoint and no row counts twice.
func TestCrewToCrewNeverEqualsCrew(t *testing.T) {
	d, _ := openTemp(t)
	put(t, d, cmsg("crew", "a", "aa-1", 1, bus.MsgTask))
	var before int64
	tx(t, d, func(x bus.Tx) (err error) { before, err = x.CrewLastSeq("crew"); return err })
	bad := cmsg("crew", "a", "aa-2", 1, bus.MsgTask)
	bad.ToCrew = "crew"
	err := d.Tx(context.Background(), func(x bus.Tx) error { _, err := x.CrewInsert(bad); return err })
	if err == nil {
		t.Error("a row with to_crew equal to crew was stored")
	}
	tx(t, d, func(x bus.Tx) error {
		after, err := x.CrewLastSeq("crew")
		eqs(t, "CrewLastSeq after the refused insert", []any{after, err}, []any{before, nil})
		return nil
	})
}

// TestCrewInboxQueryPlanUsesToCrewIndex: the inbox read finds the rows addressed into a crew by
// the (to_crew, to_session, seq) index, still has no correlated subquery, and still finds the
// reader's roots by the (crew, writer) index.
func TestCrewInboxQueryPlanUsesToCrewIndex(t *testing.T) {
	d, _ := openTemp(t)
	plan, err := d.InboxPlan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("inbox query plan:\n%s", strings.Join(plan, "\n"))
	if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "crew_messages_by_to_crew") }) {
		t.Errorf("the rows addressed into the crew are not found by the to_crew index:\n%s", strings.Join(plan, "\n"))
	}
	if slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "CORRELATED") }) {
		t.Errorf("the inbox query has a correlated subquery:\n%s", strings.Join(plan, "\n"))
	}
	if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "crew_messages_by_writer (crew=? AND writer=?)") }) {
		t.Errorf("the roots the reader wrote are not found by the (crew, writer) index:\n%s", strings.Join(plan, "\n"))
	}
}
