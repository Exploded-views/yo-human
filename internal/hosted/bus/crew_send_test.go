package bus_test

import (
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func TestSendStoresEveryLongKind(t *testing.T) {
	e := newCrews(t)
	for _, m := range []bus.CrewMessage{task("a", "aa-1", "b"), ask("a", "aa-2", "b"), info("a", "aa-3", "b"),
		func() bus.CrewMessage { m := info("a", "aa-4", "b"); m.Kind = bus.MsgAnswer; return m }()} {
		r := e.send(t, crewTok, m)
		got := r.Message
		same(t, "long kind "+string(m.Kind), []any{r.Outcome, got.Crew, got.By, got.State, got.Kind, got.To, got.Body},
			[]any{bus.OutcomeCreated, "crew", "a", bus.StateRootOpen, m.Kind, "b", m.Body})
		same(t, "long kind "+string(m.Kind)+" set by the bus", []bool{got.Seq > 0, !got.Created.IsZero()}, []bool{true, true})
	}
}

func TestSendRefusesAnythingButANodeCredential(t *testing.T) {
	e := newCrews(t)
	for _, p := range []bus.Principal{duet, {Kind: bus.PrincipalDesk, Name: "desk"}, {Kind: bus.PrincipalNode, Name: "n", Swarm: "human"}} {
		wantCode(t, e.sendErr(p, task("a", "aa-1", "b")), bus.CodeForbidden)
	}
}

func TestSendWriterMustBeRegisteredInTheTokensCrew(t *testing.T) {
	e := newCrews(t)
	for _, w := range []string{"nobody", "x"} { // unknown, another crew's session
		be := errWithCode(t, e.sendErr(crewTok, task(w, "aa-1", "b")), bus.CodeForbidden)
		if strings.Contains(be.What+be.Valid+be.Fix, "other") {
			t.Errorf("writer %q: the error names another crew: %v", w, be)
		}
	}
	// A crew token must name its writer: an empty one is invalid, not forbidden.
	if be := errWithCode(t, e.sendErr(crewTok, task("", "aa-1", "b")), bus.CodeInvalid); be.What != "writer" {
		t.Errorf("an empty writer: What = %q, want writer", be.What)
	}
	// A crew's session writes through its own crew's token only.
	wantCode(t, e.sendErr(otherTok, task("a", "aa-1", "b")), bus.CodeForbidden)
	e.send(t, otherTok, task("x", "xx-1", "y"))
}

func TestSendIDPrefixMustBeTheWriters(t *testing.T) {
	e := newCrews(t)
	wantCode(t, e.sendErr(crewTok, task("a", "bb-1", "b")), bus.CodePrefixNotWriter) // another session's prefix
	wantCode(t, e.sendErr(crewTok, task("a", "zz-1", "b")), bus.CodePrefixNotWriter) // nobody's
	wantCode(t, e.sendErr(crewTok, task("a", "xx-1", "b")), bus.CodePrefixNotWriter) // another crew's
	for _, id := range []string{"", "aa", "aa-", "aa-x", "AA-1", "aa_1", "-1", "1-1"} {
		wantCode(t, e.sendErr(crewTok, task("a", id, "b")), bus.CodeInvalid)
	}
	e.send(t, crewTok, task("a", "aa-7", "b"))
}

func TestSendReservedByIsRefused(t *testing.T) {
	e := newCrews(t)
	for _, by := range []string{"owner", "owner-script", "watcher", "default"} {
		m := task("a", "aa-1", "b")
		m.By = by
		wantCode(t, e.sendErr(crewTok, m), bus.CodeReservedBy)
		m.Via = "a" // a relay does not make it allowed
		wantCode(t, e.sendErr(crewTok, m), bus.CodeReservedBy)
	}
}

func TestSendByIsTheWriterUnlessViaIsTheWriter(t *testing.T) {
	e := newCrews(t)
	m := task("a", "aa-1", "b")
	m.By = "a"
	if got := e.send(t, crewTok, m).Message; got.By != "a" || got.Via != "" {
		t.Errorf("by=writer: %+v", got)
	}
	m = task("a", "aa-2", "b")
	m.By = "c" // someone else, with no via
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	m.Via = "c" // via must be the writer
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	m = task("a", "aa-2", "b")
	m.Via = "a" // via with no by
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	m.By, m.Via = "c", "a" // a relay of c's words by a
	if got := e.send(t, crewTok, m).Message; got.By != "c" || got.Via != "a" || got.Writer != "a" {
		t.Errorf("relay: %+v", got)
	}
	m = task("a", "aa-3", "b")
	m.By, m.Via = "x", "a" // by from another crew
	wantCode(t, e.sendErr(crewTok, m), bus.CodeForbidden)
	m.By = "Not A Name"
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
}

func TestSendToMustBeASessionOfTheSendersCrew(t *testing.T) {
	e := newCrews(t)
	before := len(e.crewInbox(t, otherTok, bus.InboxQuery{Reader: "x", Since: ptr(0)}).Messages)
	for _, to := range []string{"x", "y", "nobody", "human", "fleet", "hub", "crew:crew", "crews:crew,other", "all:repo#1", "crew:other"} {
		be := errWithCode(t, e.sendErr(crewTok, task("a", "aa-1", to)), bus.CodeForbidden)
		if text := be.What + be.Valid + be.Fix; strings.Contains(text, "other") || strings.Contains(text, `"x"`) || strings.Contains(text, "xx") {
			t.Errorf("to %q: the error names another crew or session: %v", to, be)
		}
	}
	wantCode(t, e.sendErr(crewTok, task("a", "aa-1", "")), bus.CodeInvalid)
	if got := len(e.crewInbox(t, otherTok, bus.InboxQuery{Reader: "x", Since: ptr(0)}).Messages); got != before {
		t.Errorf("the other crew's inbox grew from %d to %d", before, got)
	}
	e.send(t, crewTok, task("a", "aa-1", "a")) // a session may write to itself
}

func TestSendRevRules(t *testing.T) {
	e := newCrews(t)
	first := e.send(t, crewTok, task("a", "aa-1", "b")).Message
	again := e.send(t, crewTok, task("a", "aa-1", "b"))
	same(t, "same rev, same content", []any{again.Outcome, again.Message.Seq}, []any{bus.OutcomeUnchanged, first.Seq})
	changed := task("a", "aa-1", "b")
	changed.Body = "other words"
	wantCode(t, e.sendErr(crewTok, changed), bus.CodeInvalid) // the same rev, other content
	changed.Rev = 0
	wantCode(t, e.sendErr(crewTok, changed), bus.CodeInvalid) // no rev at all
	changed.Rev = 2
	r := e.send(t, crewTok, changed)
	same(t, "a higher rev", []any{r.Outcome, r.Message.Rev, r.Message.State, r.Message.Seq > first.Seq},
		[]any{bus.OutcomeSuperseded, 2, bus.StateRootOpen, true})
	be := errWithCode(t, e.sendErr(crewTok, task("a", "aa-1", "b")), bus.CodeStaleRevision) // rev 1 again
	if !strings.Contains(be.Valid, "2") {
		t.Errorf("stale_revision valid = %q, want it to name the current rev 2", be.Valid)
	}
	th := e.threads(t, crewTok, "aa-1", "")
	same(t, "the thread after rev 2", []any{len(th), th[0].Root.Rev, th[0].State}, []any{1, 2, bus.StateRootOpen})
	same(t, "the same rev 2 again", e.send(t, crewTok, changed).Outcome, bus.OutcomeUnchanged)
}

func TestSendRevCanChangeTheKind(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, ask("a", "aa-1", "b"))
	m := task("a", "aa-1", "b")
	m.Rev = 2
	if r := e.send(t, crewTok, m); r.Outcome != bus.OutcomeSuperseded || r.Message.Kind != bus.MsgTask {
		t.Errorf("rev 2 as a task: %+v", r)
	}
}

func TestSendShortKindsAreKeyedByWriterKindAndRe(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, crewTok, task("a", "aa-2", "b"))
	for _, k := range []bus.MsgKind{bus.MsgAck, bus.MsgDone, bus.MsgNack, bus.MsgRevoke, bus.MsgBlocked} {
		m := short(k, "b", "aa-1@1", "first")
		first := e.send(t, crewTok, m) // to defaults to the root's writer
		same(t, string(k)+" first", []any{first.Outcome, first.Message.ID, first.Message.Rev, first.Message.State, first.Message.To},
			[]any{bus.OutcomeCreated, "", 0, bus.RootState(""), "a"})
		again := e.send(t, crewTok, m)
		same(t, string(k)+" a repeat with the same body", []any{again.Outcome, again.Message.Seq}, []any{bus.OutcomeUnchanged, first.Message.Seq})
		m.Body = "second"
		r := e.send(t, crewTok, m)
		same(t, string(k)+" a different body", []any{r.Outcome, r.Message.Seq > first.Message.Seq}, []any{bus.OutcomeSuperseded, true})
		m.Writer = "c" // another writer has its own key
		same(t, string(k)+" another writer", e.send(t, crewTok, m).Outcome, bus.OutcomeCreated)
		m = short(k, "b", "aa-2@1", "second") // another re has its own key
		same(t, string(k)+" another re", e.send(t, crewTok, m).Outcome, bus.OutcomeCreated)
	}
	// The history is kept: both bodies are in the thread, in order.
	var acks []string
	for _, r := range e.threads(t, crewTok, "aa-1", "")[0].Replies {
		if r.Kind == bus.MsgAck && r.Writer == "b" {
			acks = append(acks, r.Body)
		}
	}
	same(t, "b's acks in the thread", acks, []string{"first", "second"})
}

func TestSendShortKindKeyIncludesTheKind(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "same"))
	if r := e.send(t, crewTok, short(bus.MsgNack, "b", "aa-1@1", "same")); r.Outcome != bus.OutcomeCreated {
		t.Errorf("a nack with an ack's body = %+v", r)
	}
}

func TestSendRequiredFields(t *testing.T) {
	e := newCrews(t)
	cases := []struct {
		name string
		m    bus.CrewMessage
		what string
	}{
		{"task without needs", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Needs = ""; return m }(), "needs"},
		{"info without needs", func() bus.CrewMessage { m := info("a", "aa-1", "b"); m.Needs = ""; return m }(), "needs"},
		{"needs outside the set", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Needs = "maybe"; return m }(), "needs"},
		{"ask without due", func() bus.CrewMessage { m := ask("a", "aa-1", "b"); m.Due = time.Time{}; return m }(), "due"},
		{"task without due", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Due = time.Time{}; return m }(), "due"},
		{"task without eta", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Eta = time.Time{}; return m }(), "eta"},
		{"task without body", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Body = ""; return m }(), "body"},
		{"unknown kind", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Kind = "gossip"; return m }(), "kind"},
		{"short without re", short(bus.MsgAck, "b", "", "x"), "re"},
		{"short with a malformed re", short(bus.MsgAck, "b", "aa-1", "x"), "re"},
		{"short with rev zero in re", short(bus.MsgAck, "b", "aa-1@0", "x"), "re"},
		{"short with an id", func() bus.CrewMessage { m := short(bus.MsgAck, "b", "aa-1@1", "x"); m.ID = "bb-1"; return m }(), "id"},
		{"short with a rev", func() bus.CrewMessage { m := short(bus.MsgAck, "b", "aa-1@1", "x"); m.Rev = 1; return m }(), "rev"},
		{"short with needs outside the set", func() bus.CrewMessage { m := short(bus.MsgAck, "b", "aa-1@1", "x"); m.Needs = "maybe"; return m }(), "needs"},
		{"short with a bad class", func() bus.CrewMessage { m := short(bus.MsgAck, "b", "aa-1@1", "x"); m.Class = "X"; return m }(), "class"},
		{"short with sup", func() bus.CrewMessage { m := short(bus.MsgAck, "b", "aa-1@1", "x"); m.Sup = "aa-1@1"; return m }(), "sup"},
		{"short with a bad dep", func() bus.CrewMessage { m := short(bus.MsgAck, "b", "aa-1@1", "x"); m.Dep = "bad dep"; return m }(), "dep"},
		{"a rev past nine digits", func() bus.CrewMessage { m := task("a", "aa-1", "b"); m.Rev = bus.MaxRev + 1; return m }(), "rev"},
	}
	e.send(t, crewTok, task("a", "aa-1", "b"))
	for _, c := range cases {
		be := errWithCode(t, e.sendErr(crewTok, c.m), bus.CodeInvalid)
		if be.What != c.what {
			t.Errorf("%s: what = %q, want %q", c.name, be.What, c.what)
		}
	}
	// Not required where the design does not require them.
	e.send(t, crewTok, info("a", "aa-2", "b"))
	e.send(t, crewTok, short(bus.MsgAck, "b", "aa-1@1", "")) // a short kind's body may be empty
}

func TestSendRefusesTheKindsAndFieldsOutsideSlice1(t *testing.T) {
	e := newCrews(t)
	for _, k := range []bus.MsgKind{"ruling", "intent", "status", "followup", "checkin", "human", ""} {
		m := task("a", "aa-1", "b")
		m.Kind = k
		wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	}
}

func TestSendReAndSupMustNameAVisibleMessage(t *testing.T) {
	e := newCrews(t)
	e.send(t, crewTok, task("a", "aa-1", "b"))
	e.send(t, otherTok, task("x", "xx-1", "y"))
	for _, ref := range []string{"aa-9@1", "aa-1@2", "xx-1@1" /* another crew's */, "zz-1@1"} {
		m := info("b", "bb-1", "a")
		m.Re = ref
		wantCode(t, e.sendErr(crewTok, m), bus.CodeNotFound)
		m.Re, m.Sup = "", ref
		wantCode(t, e.sendErr(crewTok, m), bus.CodeNotFound)
		wantCode(t, e.sendErr(crewTok, short(bus.MsgAck, "b", ref, "x")), bus.CodeNotFound)
	}
	for _, bad := range []string{"aa-1", "aa-1@", "@1", "aa-1@x", "AA-1@1", "aa-1@1 "} {
		m := info("b", "bb-1", "a")
		m.Re = bad
		wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
		m.Re, m.Sup = "", bad
		wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	}
	m := info("b", "bb-1", "a")
	m.Re, m.Sup = "aa-1@1", "aa-1@1"
	e.send(t, crewTok, m)
	// The refusal is the same for a message that does not exist and for another crew's.
	same(t, "not_found for another crew's and a missing id",
		errWithCode(t, e.sendErr(crewTok, short(bus.MsgAck, "b", "xx-1@1", "x")), bus.CodeNotFound),
		errWithCode(t, e.sendErr(crewTok, short(bus.MsgAck, "b", "xx-9@1", "x")), bus.CodeNotFound))
}

func TestSendTextLimits(t *testing.T) {
	e := newCrews(t)
	m := info("a", "aa-1", "b")
	m.Body = strings.Repeat("é", bus.MaxMessageBody) // characters, not bytes
	e.send(t, crewTok, m)
	m = info("a", "aa-2", "b")
	m.Body = strings.Repeat("é", bus.MaxMessageBody+1)
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	for _, body := range []string{"two\nlines", "tab\there", "bad\xffutf8", "zero" + string(rune(0x200b)) + "width"} {
		m.Body = body
		wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	}
	m = info("a", "aa-3", "b")
	m.Detail = strings.Repeat("d", bus.MaxDetail-2) + "\n\n" // a detail may have lines
	e.send(t, crewTok, m)
	m = info("a", "aa-4", "b")
	m.Detail = strings.Repeat("d", bus.MaxDetail+1)
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
	m.Detail = "bad\xffutf8"
	wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
}

func TestSendFieldShapes(t *testing.T) {
	e := newCrews(t)
	for name, edit := range map[string]func(*bus.CrewMessage){
		"class":  func(m *bus.CrewMessage) { m.Class = "X" },
		"scope":  func(m *bus.CrewMessage) { m.Scope = "has space" },
		"scope2": func(m *bus.CrewMessage) { m.Scope = strings.Repeat("s", 200) },
		"model":  func(m *bus.CrewMessage) { m.Model = "Opus 4" },
		"dep":    func(m *bus.CrewMessage) { m.Dep = "bad dep" },
		"dep2":   func(m *bus.CrewMessage) { m.Dep = strings.Repeat("r-1@1,", 20) },
	} {
		m := task("a", "aa-1", "b")
		edit(&m)
		wantCode(t, e.sendErr(crewTok, m), bus.CodeInvalid)
		_ = name
	}
	m := task("a", "aa-1", "b")
	m.Class, m.Model, m.Dep, m.Scope = "G", "opus", "r-4@1,r-5@2", "repo#81"
	got := e.send(t, crewTok, m).Message
	if got.Class != "G" || got.Model != "opus" || got.Dep != "r-4@1,r-5@2" || got.Scope != "repo#81" {
		t.Errorf("stored = %+v", got)
	}
	m = task("a", "aa-2", "b")
	m.Needs = "owner"
	e.send(t, crewTok, m)
}

func TestSendWakesTheCrewsReaders(t *testing.T) {
	e := newCrews(t)
	woken := 0
	e.l.OnCommit = func() { woken++ }
	b := bus.New(e.d, e.now, e.l)
	if _, err := b.Send(t.Context(), crewTok, task("a", "aa-1", "b")); err != nil || woken != 1 {
		t.Fatalf("send: err=%v woken=%d, want one commit notice", err, woken)
	}
	if _, err := b.Send(t.Context(), crewTok, task("a", "aa-1", "b")); err != nil || woken != 1 {
		t.Errorf("an unchanged send woke the readers: woken=%d", woken)
	}
}
