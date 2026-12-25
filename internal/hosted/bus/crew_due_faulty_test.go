package bus_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func (t *faultyTx) CrewOverdue(before, notBefore time.Time) ([]bus.CrewMessage, error) {
	if err := t.hit("CrewOverdue"); err != nil {
		return nil, err
	}
	return t.Tx.CrewOverdue(before, notBefore)
}

func (t *faultyTx) CrewRepliedBy(c, id string, rev int, w string) (bool, error) {
	if err := t.hit("CrewRepliedBy"); err != nil {
		return false, err
	}
	return t.Tx.CrewRepliedBy(c, id, rev, w)
}

func (t *faultyTx) CrewLeads(c string) ([]string, error) {
	if err := t.hit("CrewLeads"); err != nil {
		return nil, err
	}
	return t.Tx.CrewLeads(c)
}

func (t *faultyTx) CrewDueNudged(c, id string, rev int, to string) (bool, error) {
	if err := t.hit("CrewDueNudged"); err != nil {
		return false, err
	}
	return t.Tx.CrewDueNudged(c, id, rev, to)
}

func (t *faultyTx) CrewDueNudge(c, id string, rev int, to string, at time.Time) (int64, bool, error) {
	if err := t.hit("CrewDueNudge"); err != nil {
		return 0, false, err
	}
	return t.Tx.CrewDueNudge(c, id, rev, to, at)
}

// TestDueSweepStoreFailureIsInternalAndStoresNoNudge: every store call a sweep makes can fail;
// the sweep returns internal with no detail of the cause, and no nudge is left behind, even when
// an earlier nudge of the same sweep had been inserted. The first look makes each of its reads once
// here, as the first line already owes a nudge, so a second call of a read is the transaction's.
func TestDueSweepStoreFailureIsInternalAndStoresNoNudge(t *testing.T) {
	for _, c := range []struct {
		name, method string
		nth          int
	}{
		{"overdue read of the first look", "CrewOverdue", 1},
		{"replied-by read of the first look", "CrewRepliedBy", 1},
		{"leads read of the first look", "CrewLeads", 1},
		{"marker read of the first look", "CrewDueNudged", 1},
		{"overdue read", "CrewOverdue", 2},
		{"replied-by read", "CrewRepliedBy", 2},
		{"leads read", "CrewLeads", 2},
		{"marker of the first nudge", "CrewDueNudge", 1},
		{"marker of the second nudge", "CrewDueNudge", 2},
		{"insert of the first nudge", "CrewInsert", 1},
		{"insert of the second nudge", "CrewInsert", 2},
		{"replied-by read of the second root", "CrewRepliedBy", 3},
	} {
		e := newCrews(t)
		e.send(t, crewTok, task("b", "bb-1", "c"))
		e.send(t, crewTok, task("c", "cc-1", "b"))
		before := e.lastSeq(t)
		f := &faulty{Store: e.d, method: c.method, nth: c.nth}
		// The sends above went through e.b; only the sweep uses the faulty store.
		_, err := bus.New(f, e.now, e.l).DueSweep(context.Background(), pastDue(), dueGrace)
		be := errWithCode(t, err, bus.CodeInternal)
		if strings.Contains(be.What+be.Valid+be.Fix+be.Error(), "secret") {
			t.Errorf("%s: the error leaks the cause: %v", c.name, be)
		}
		if f.calls < c.nth {
			t.Errorf("%s: the %s call number %d never happened (%d calls)", c.name, c.method, c.nth, f.calls)
		}
		if e.lastSeq(t) != before {
			t.Errorf("%s: a failed sweep left a nudge behind", c.name)
		}
		if got := e.sweep(t, pastDue()); len(got) != 4 {
			t.Errorf("%s: a sweep after the failure stored %d nudges, want 4 (the failed one must not have used up its markers)", c.name, len(got))
		}
	}
}

// TestDueSweepNudgesARecipientOnceWhenTheWriterIsAnotherLead: the addressee is a lead and the
// author, here also the writer, is another lead, so the author is listed twice (as a lead and as
// the author) and is nudged once.
func TestDueSweepNudgesARecipientOnceWhenTheWriterIsAnotherLead(t *testing.T) {
	e := newCrews(t)
	if err := e.d.SetRegistry(bus.Registered{Session: "d", Crew: "crew", Prefix: "dd", Role: bus.RoleLead}); err != nil {
		t.Fatal(err)
	}
	root := task("d", "dd-1", "a")
	e.send(t, crewTok, root)
	wantNudges(t, "overdue task d->a, both leads", e.sweep(t, pastDue()), root, "a", "d")
}
