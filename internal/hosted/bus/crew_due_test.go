package bus_test

import (
	"context"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

const dueGrace = 5 * time.Minute

// sweep runs the due watcher at time at.
func (e *env) sweep(t *testing.T, at time.Time) []bus.CrewMessage {
	t.Helper()
	out, err := e.b.DueSweep(context.Background(), at, dueGrace)
	if err != nil {
		t.Fatalf("DueSweep(%s): %v", at, err)
	}
	return out
}

// pastDue is a sweep time safely after later()+dueGrace.
func pastDue() time.Time { return later().Add(dueGrace + time.Minute) }

func recipients(ms []bus.CrewMessage) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.To)
	}
	sort.Strings(out)
	return out
}

// wantNudges fails unless got is exactly one nudge per name in to for root (id@rev), with every
// field the rules pin.
func wantNudges(t *testing.T, what string, got []bus.CrewMessage, root bus.CrewMessage, to ...string) {
	t.Helper()
	want := append([]string{}, to...)
	sort.Strings(want)
	if r := recipients(got); !equalStrings(r, want) {
		t.Fatalf("%s: nudged %v, want %v", what, r, want)
	}
	ref := root.ID + "@" + itoa(root.Rev)
	seen := map[string]bool{}
	for _, m := range got {
		if m.Writer != "watcher" || m.By != "watcher" {
			t.Fatalf("%s: nudge to %s: writer/by = %q/%q, want watcher/watcher", what, m.To, m.Writer, m.By)
		}
		if !strings.HasPrefix(m.ID, "w-") || seen[m.ID] {
			t.Fatalf("%s: nudge to %s: id %q, want a unique w- id (seen %v)", what, m.To, m.ID, seen)
		}
		seen[m.ID] = true
		wantNudgeFields(t, what, m, root, ref)
	}
}

// wantNudgeFields checks the rev, kind, scope, needs, due, re and body of one nudge.
func wantNudgeFields(t *testing.T, what string, m, root bus.CrewMessage, ref string) {
	t.Helper()
	if m.Rev != 1 || m.Kind != bus.MsgInfo || m.Scope != root.Scope || m.Needs != "none" || !m.Due.IsZero() || m.Re != ref {
		t.Fatalf("%s: nudge to %s: rev/kind/scope/needs/due/re = %d/%s/%q/%q/%s/%q, want 1/info/%q/none/zero/%q",
			what, m.To, m.Rev, m.Kind, m.Scope, m.Needs, m.Due, m.Re, root.Scope, ref)
	}
	for _, part := range []string{ref, root.To, root.Due.UTC().Format(time.RFC3339)} {
		if !strings.Contains(m.Body, part) {
			t.Fatalf("%s: nudge to %s: body %q lacks %q", what, m.To, m.Body, part)
		}
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

func TestDueSweepNudgesAnOverdueTaskToTheAddresseeAndTheLead(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	wantNudges(t, "overdue task b->c", e.sweep(t, pastDue()), root, "c", "a")
}

func TestDueSweepWaitsOutTheGraceAndTheDue(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	for name, at := range map[string]time.Time{
		"at due+grace exactly": later().Add(dueGrace),
		"before due":           later().Add(-time.Minute),
		"at due":               later(),
	} {
		if got := e.sweep(t, at); len(got) != 0 {
			t.Fatalf("%s: nudged %v, want none", name, recipients(got))
		}
	}
}

func TestDueSweepLeadRecipientRules(t *testing.T) {
	for _, tc := range []struct {
		name   string
		wantTo []string
		root   bus.CrewMessage
	}{
		{"writer is lead", []string{"b", "a"}, task("a", "aa-1", "b")},
		{"addressee is lead", []string{"a", "b"}, task("b", "bb-1", "a")},
	} {
		e := newCrews(t)
		e.send(t, crewTok, tc.root)
		wantNudges(t, tc.name, e.sweep(t, pastDue()), tc.root, tc.wantTo...)
	}
}

func TestDueSweepWatchesAsks(t *testing.T) {
	e := newCrews(t)
	root := ask("c", "cc-1", "b")
	e.send(t, crewTok, root)
	wantNudges(t, "overdue ask c->b", e.sweep(t, pastDue()), root, "b", "a")
}

func TestDueSweepIgnoresAnswerAndInfoWithADue(t *testing.T) {
	e := newCrews(t)
	for i, k := range []bus.MsgKind{bus.MsgAnswer, bus.MsgInfo} {
		m := info("b", []string{"bb-1", "bb-2"}[i], "c")
		m.Kind, m.Due = k, later()
		e.send(t, crewTok, m)
	}
	if got := e.sweep(t, pastDue()); len(got) != 0 {
		t.Fatalf("answer and info with a due: nudged %v, want none", recipients(got))
	}
}

func TestDueSweepIgnoresNeedsOwner(t *testing.T) {
	e := newCrews(t)
	m := task("b", "bb-1", "c")
	m.Needs = "owner"
	e.send(t, crewTok, m)
	if got := e.sweep(t, pastDue()); len(got) != 0 {
		t.Fatalf("needs owner: nudged %v, want none", recipients(got))
	}
}

func TestDueSweepIgnoresALineThatIsNoLongerOpen(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    bus.CrewMessage
	}{
		{"acked by to", short(bus.MsgAck, "c", "bb-1@1", "on it")},
		{"nacked by to", short(bus.MsgNack, "c", "bb-1@1", "no")},
		{"blocked by to", short(bus.MsgBlocked, "c", "bb-1@1", "waiting")},
		{"done by to", short(bus.MsgDone, "c", "bb-1@1", "finished")},
		{"revoked by writer", short(bus.MsgRevoke, "b", "bb-1@1", "withdrawn")},
	} {
		e := newCrews(t)
		e.send(t, crewTok, task("b", "bb-1", "c"))
		e.send(t, crewTok, tc.m)
		if got := e.sweep(t, pastDue()); len(got) != 0 {
			t.Fatalf("%s: nudged %v, want none", tc.name, recipients(got))
		}
	}
}

func TestDueSweepIgnoresALineWhoseAddresseeRepliedAfterIt(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("b", "bb-1", "c"))
	reply := info("c", "cc-1", "b")
	reply.Kind, reply.Re = bus.MsgAnswer, "bb-1@1"
	e.send(t, crewTok, reply)
	if got := e.sweep(t, pastDue()); len(got) != 0 {
		t.Fatalf("reply by to: nudged %v, want none", recipients(got))
	}
}

func TestDueSweepStillNudgesWhenOnlySomeoneElseReplied(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	reply := info("a", "aa-1", "b")
	reply.Kind, reply.Re = bus.MsgAnswer, "bb-1@1"
	e.send(t, crewTok, reply)
	wantNudges(t, "reply by a third session", e.sweep(t, pastDue()), root, "c", "a")
}

func TestDueSweepSupersededRevIsNotNudgedAndTheNewRevIsOnceAfterItsOwnDue(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	rev2 := task("a", "aa-1", "b")
	rev2.Rev, rev2.Due, rev2.Eta, rev2.Body = 2, later().Add(2*time.Hour), later().Add(3*time.Hour), "new words"
	e.send(t, crewTok, rev2)
	if got := e.sweep(t, later().Add(10*time.Minute)); len(got) != 0 {
		t.Fatalf("after rev 1's due, before rev 2's: nudged %v, want none", recipients(got))
	}
	got := e.sweep(t, later().Add(2*time.Hour+10*time.Minute))
	wantNudges(t, "rev 2 overdue", got, rev2, "b", "a")
	for _, m := range got {
		if !strings.HasSuffix(m.Re, "@2") {
			t.Fatalf("nudge to %s: re = %q, want it to end @2", m.To, m.Re)
		}
	}
	if again := e.sweep(t, later().Add(3*time.Hour)); len(again) != 0 {
		t.Fatalf("rev 2 swept again: nudged %v, want none", recipients(again))
	}
}

func TestDueSweepNudgesOncePerRevAndRecipient(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	wantNudges(t, "first sweep", e.sweep(t, pastDue()), root, "c", "a")
	if again := e.sweep(t, pastDue()); len(again) != 0 {
		t.Fatalf("second sweep at the same time: nudged %v, want none", recipients(again))
	}
	if again := e.sweep(t, pastDue().Add(time.Hour)); len(again) != 0 {
		t.Fatalf("later sweep: nudged %v, want none", recipients(again))
	}
	for _, reader := range []string{"c", "a"} {
		n := 0
		for _, m := range e.crewInbox(t, crewTok, bus.InboxQuery{Reader: reader, Since: ptr(0)}).Messages {
			if m.Writer == "watcher" {
				n++
			}
		}
		if n != 1 {
			t.Fatalf("%s's inbox holds %d nudges after two sweeps, want 1", reader, n)
		}
	}
}

func TestDueSweepStaysInsideItsCrew(t *testing.T) {
	e := newCrews(t)
	root := task("y", "yy-1", "x")
	e.send(t, otherTok, root)
	wantNudges(t, "overdue task y->x in other", e.sweep(t, pastDue()), root, "x", "y")
	for _, reader := range []string{"a", "b", "c"} {
		for _, m := range e.crewInbox(t, crewTok, bus.InboxQuery{Reader: reader, Since: ptr(0)}).Messages {
			t.Fatalf("crew's %s got %+v from the other crew's overdue task, want nothing", reader, m)
		}
	}
}

func TestDueSweepNudgeShowsInTheRecipientsInbox(t *testing.T) {
	e := newCrews(t)
	root := task("b", "bb-1", "c")
	e.send(t, crewTok, root)
	sent := e.sweep(t, pastDue())
	var want bus.CrewMessage
	for _, m := range sent {
		if m.To == "c" {
			want = m
		}
	}
	if want.ID == "" {
		t.Fatalf("no nudge to c in %v", recipients(sent))
	}
	var got []bus.CrewMessage
	for _, m := range e.crewInbox(t, crewTok, bus.InboxQuery{Reader: "c", Since: ptr(0)}).Messages {
		if m.Writer == "watcher" {
			got = append(got, m)
		}
	}
	if len(got) != 1 || got[0].ID != want.ID || got[0].Re != "bb-1@1" || got[0].Body != want.Body {
		t.Fatalf("c's watcher messages = %+v, want exactly %+v", got, want)
	}
}
