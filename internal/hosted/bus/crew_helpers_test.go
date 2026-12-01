package bus_test

import (
	"context"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// Two crews. In crew: a (prefix aa, lead), b (bb) and c (cc). In other: x (xx, lead) and y (yy).
var (
	crewTok  = node("tok-crew", "crew")
	otherTok = node("tok-other", "other")
)

func (e *env) crews(t *testing.T) *env {
	t.Helper()
	for _, r := range []bus.Registered{
		{Session: "a", Crew: "crew", Prefix: "aa", Role: bus.RoleLead},
		{Session: "b", Crew: "crew", Prefix: "bb", Role: bus.RoleMember},
		{Session: "c", Crew: "crew", Prefix: "cc", Role: bus.RoleMember},
		{Session: "x", Crew: "other", Prefix: "xx", Role: bus.RoleLead},
		{Session: "y", Crew: "other", Prefix: "yy", Role: bus.RoleMember},
	} {
		if err := e.d.SetRegistry(r); err != nil {
			t.Fatalf("SetRegistry %v: %v", r, err)
		}
	}
	return e
}

func newCrews(t *testing.T) *env { return newEnv(t).crews(t) }

func later() time.Time { return t0.Add(time.Hour) }

// task is a well-formed rev 1 task from writer w to session to, with id <prefix>-<n>.
func task(w, id, to string) bus.CrewMessage {
	return bus.CrewMessage{Writer: w, ID: id, Rev: 1, Kind: bus.MsgTask, To: to, Scope: "repo#1", Needs: "none",
		Due: later(), Eta: later().Add(time.Hour), Body: "do the thing"}
}

// ask is a well-formed rev 1 ask.
func ask(w, id, to string) bus.CrewMessage {
	m := task(w, id, to)
	m.Kind, m.Eta, m.Body = bus.MsgAsk, time.Time{}, "which port?"
	return m
}

// info is a well-formed rev 1 info: no due, no eta.
func info(w, id, to string) bus.CrewMessage {
	m := task(w, id, to)
	m.Kind, m.Due, m.Eta, m.Body = bus.MsgInfo, time.Time{}, time.Time{}, "fyi"
	return m
}

// short is a well-formed short message: kind k from w naming re (id@rev).
func short(k bus.MsgKind, w, re, body string) bus.CrewMessage {
	return bus.CrewMessage{Writer: w, Kind: k, Re: re, Body: body}
}

func (e *env) send(t *testing.T, p bus.Principal, m bus.CrewMessage) bus.SendResult {
	t.Helper()
	r, err := e.b.Send(context.Background(), p, m)
	if err != nil {
		t.Fatalf("Send %s %s%s: %v", m.Kind, m.ID, m.Re, err)
	}
	return r
}

func (e *env) sendErr(p bus.Principal, m bus.CrewMessage) error {
	_, err := e.b.Send(context.Background(), p, m)
	return err
}

func (e *env) threads(t *testing.T, p bus.Principal, id, scope string) []bus.CrewThread {
	t.Helper()
	th, err := e.b.Threads(context.Background(), p, id, scope)
	if err != nil {
		t.Fatalf("Threads(%q, %q): %v", id, scope, err)
	}
	return th
}

// state is the derived state of root id as crew's node sees it.
func (e *env) state(t *testing.T, id string) bus.RootState {
	t.Helper()
	th := e.threads(t, crewTok, id, "")
	if len(th) != 1 {
		t.Fatalf("thread %s: %d threads", id, len(th))
	}
	return th[0].State
}

func (e *env) crewInbox(t *testing.T, p bus.Principal, q bus.InboxQuery) bus.InboxResult {
	t.Helper()
	r, err := e.b.CrewInbox(context.Background(), p, q)
	if err != nil {
		t.Fatalf("CrewInbox %+v: %v", q, err)
	}
	return r
}

// revision reads one stored rev of a root in crew straight from the store.
func (e *env) revision(t *testing.T, id string, rev int) (m bus.CrewMessage, err error) {
	t.Helper()
	err = e.d.Tx(context.Background(), func(x bus.Tx) error {
		var found bool
		if m, found, err = x.CrewAt("crew", id, rev); err == nil && !found {
			err = bus.ErrNotFound
		}
		return err
	})
	return m, err
}

func bodies(ms []bus.CrewMessage) []string {
	out := []string{}
	for _, m := range ms {
		out = append(out, m.Body)
	}
	return out
}

func ptr(n int64) *int64 { return &n }
