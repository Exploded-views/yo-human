package web_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/web"
)

// registerCrews registers a (aa, lead) and b (bb) in crew, and x (xx) and y (yy) in other, which
// are the swarms of the harness's two node tokens.
func (h *harness) registerCrews() *harness {
	h.t.Helper()
	for _, r := range []bus.Registered{
		{Session: "a", Crew: "crew", Prefix: "aa", Role: bus.RoleLead},
		{Session: "b", Crew: "crew", Prefix: "bb", Role: bus.RoleMember},
		{Session: "x", Crew: "other", Prefix: "xx", Role: bus.RoleLead},
		{Session: "y", Crew: "other", Prefix: "yy", Role: bus.RoleMember},
	} {
		if err := h.d.SetRegistry(r); err != nil {
			h.t.Fatal(err)
		}
	}
	return h
}

func taskArgs(writer, id, to string) obj {
	return obj{"writer": writer, "id": id, "rev": 1, "kind": "task", "to": to, "scope": "repo#1", "needs": "none",
		"due": "2026-10-28T10:30:00Z", "eta": "2026-10-28T11:30:00Z", "body": "do the thing"}
}

func shortArgs(kind, writer, re, body string) obj {
	return obj{"writer": writer, "kind": kind, "re": re, "body": body}
}

func TestSendToolStoresAndReports(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs := h.session(h.node)
	out := mustOK(t, cs, "send", taskArgs("a", "aa-1", "b"))
	eq(t, "outcome", out["outcome"], "created")
	has(t, "message", at(out, "message").(obj), obj{"writer": "a", "id": "aa-1", "rev": json.Number("1"), "kind": "task", "to": "b",
		"crew": "crew", "by": "a", "via": "", "needs": "none", "scope": "repo#1", "state": "open", "body": "do the thing",
		"due": "2026-10-28T10:30:00Z", "eta": "2026-10-28T11:30:00Z", "re": "", "dep": "", "sup": "", "model": "", "class": "", "detail": ""})
	seqNum, _ := at(out, "message", "seq").(json.Number)
	if seq, err := seqNum.Int64(); err != nil || seq < 1 {
		t.Errorf("seq = %v", at(out, "message", "seq"))
	}
	if s, _ := at(out, "message", "created").(string); s == "" {
		t.Error("created is empty")
	}
	eq(t, "a repeat", mustOK(t, cs, "send", taskArgs("a", "aa-1", "b"))["outcome"], "unchanged")
	rev2 := forge(taskArgs("a", "aa-1", "b"), obj{"rev": 2, "body": "new words"})
	eq(t, "rev 2", mustOK(t, cs, "send", rev2)["outcome"], "superseded")
	short := mustOK(t, cs, "send", shortArgs("ack", "b", "aa-1@2", "got it"))
	has(t, "short", at(short, "message").(obj), obj{"kind": "ack", "id": "", "rev": json.Number("0"), "to": "a", "state": "", "due": ""})
	mustOK(t, cs, "send", shortArgs("blocked", "b", "aa-1@2", "waiting"))
}

func TestSendToolErrorCodes(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs := h.session(h.node)
	mustOK(t, cs, "send", taskArgs("a", "aa-1", "b"))
	for _, c := range []struct {
		name string
		args obj
		code string
	}{
		{"an unregistered writer", taskArgs("nobody", "aa-2", "b"), "forbidden"},
		{"another crew's writer", taskArgs("x", "xx-1", "y"), "forbidden"},
		{"to in another crew", taskArgs("a", "aa-2", "x"), "forbidden"},
		{"to a fleet address", taskArgs("a", "aa-2", "fleet"), "forbidden"},
		{"to the human", taskArgs("a", "aa-2", "human"), "forbidden"},
		{"another writer's prefix", taskArgs("a", "bb-2", "b"), "prefix_not_writer"},
		{"a reserved by", forge(taskArgs("a", "aa-2", "b"), obj{"by": "owner"}), "reserved_by"},
		{"a stale rev", forge(taskArgs("a", "aa-1", "b"), obj{"rev": 0}), "invalid"},
		{"a missing needs", func() obj { o := taskArgs("a", "aa-2", "b"); delete(o, "needs"); return o }(), "invalid"},
		{"a missing due", func() obj { o := taskArgs("a", "aa-2", "b"); delete(o, "due"); return o }(), "invalid"},
		{"a bad due", forge(taskArgs("a", "aa-2", "b"), obj{"due": "tomorrow"}), "invalid"},
		{"a bad eta", forge(taskArgs("a", "aa-2", "b"), obj{"eta": "soon"}), "invalid"},
		{"an unknown kind", forge(taskArgs("a", "aa-2", "b"), obj{"kind": "ruling"}), "invalid"},
		{"a missing re target", shortArgs("ack", "b", "aa-9@1", "x"), "not_found"},
	} {
		t.Logf("%s", c.name)
		mustFail(t, cs, "send", c.args, c.code)
	}
	rev2 := forge(taskArgs("a", "aa-1", "b"), obj{"rev": 2})
	mustOK(t, cs, "send", rev2)
	mustFail(t, cs, "send", taskArgs("a", "aa-1", "b"), "stale_revision")
	// The error never names another crew's session.
	e := mustFail(t, cs, "send", taskArgs("a", "aa-2", "y"), "forbidden")
	for _, k := range []string{"what", "valid", "fix"} {
		if s, _ := e[k].(string); s == "y" || s == "x" {
			t.Errorf("%s = %q", k, s)
		}
	}
}

func TestSendToolSchemaRefusesForgedAndUnknownFields(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs := h.session(h.node)
	before := h.counts()
	for _, extra := range []obj{{"default": "x"}, {"crew": "other"}, {"seq": 5}, {"created": "2026-10-28T10:30:00Z"}, {"state": "done"}, {"human": true}, {"file": "a.sh"}} {
		mustFail(t, cs, "send", forge(taskArgs("a", "aa-1", "b"), extra), "invalid")
	}
	mustFail(t, cs, "send", obj{"kind": "task"}, "invalid") // writer is required
	mustFail(t, cs, "send", obj{"writer": "a"}, "invalid")  // kind is required
	eq(t, "rows after refused calls", h.counts(), before)
}

func TestSendToolCrewComesFromTheToken(t *testing.T) {
	h := newHarness(t).registerCrews()
	mustOK(t, h.session(h.other), "send", taskArgs("x", "xx-1", "y"))
	mustFail(t, h.session(h.other), "send", taskArgs("a", "aa-1", "b"), "forbidden") // a is crew's, not other's
	got := mustOK(t, h.session(h.other), "thread", obj{"id": "xx-1"})
	eq(t, "crew", at(got, "threads", 0, "root", "crew"), "other")
}

func TestInboxToolReadsAndAcks(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs := h.session(h.node)
	mustOK(t, cs, "send", taskArgs("a", "aa-1", "b"))
	mustOK(t, cs, "send", taskArgs("a", "aa-2", "b"))
	got := mustOK(t, cs, "inbox", obj{"reader": "b"})
	eq(t, "messages", len(got["messages"].([]any)), 2)
	eq(t, "first id", at(got, "messages", 0, "id"), "aa-1")
	next := got["next"]
	nextNum, _ := next.(json.Number)
	if n, err := nextNum.Int64(); err != nil || n < 2 {
		t.Fatalf("next = %v", next)
	}
	eq(t, "resume is the seq to carry on from", got["resume"], next)
	filtered := mustOK(t, cs, "inbox", obj{"reader": "b", "since": 0, "scope": "repo#1"})
	eq(t, "a filtered read's next and resume", []any{filtered["next"], filtered["resume"]}, []any{json.Number("0"), next})
	eq(t, "a second read", len(mustOK(t, cs, "inbox", obj{"reader": "b"})["messages"].([]any)), 2) // reading moves nothing
	after := mustOK(t, cs, "inbox", obj{"reader": "b", "ack": at(got, "messages", 0, "seq")})
	eq(t, "after an ack", len(after["messages"].([]any)), 1)
	eq(t, "the ack is kept", len(mustOK(t, cs, "inbox", obj{"reader": "b"})["messages"].([]any)), 1)
	eq(t, "since 0", len(mustOK(t, cs, "inbox", obj{"reader": "b", "since": 0})["messages"].([]any)), 2)
	eq(t, "kinds", len(mustOK(t, cs, "inbox", obj{"reader": "b", "since": 0, "kinds": []string{"info"}})["messages"].([]any)), 0)
	eq(t, "scope", len(mustOK(t, cs, "inbox", obj{"reader": "b", "since": 0, "scope": "repo#1"})["messages"].([]any)), 2)
	eq(t, "an empty page is a list", mustOK(t, cs, "inbox", obj{"reader": "a"})["messages"], []any{})
}

func TestInboxToolErrors(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs := h.session(h.node)
	mustOK(t, cs, "send", taskArgs("a", "aa-1", "b"))
	mustFail(t, cs, "inbox", obj{"reader": "x"}, "forbidden") // a session of another crew
	mustFail(t, cs, "inbox", obj{"reader": "nobody"}, "forbidden")
	mustFail(t, h.session(h.other), "inbox", obj{"reader": "b"}, "forbidden")
	for _, w := range []int{-1, 26, 1000} {
		mustFail(t, cs, "inbox", obj{"reader": "b", "wait_seconds": w}, "invalid")
	}
	mustFail(t, cs, "inbox", obj{"reader": "b", "since": -1}, "invalid")
	mustFail(t, cs, "inbox", obj{"reader": "b", "ack": -1}, "invalid")
	mustFail(t, cs, "inbox", obj{"reader": "b", "ack": 999}, "invalid")
	mustFail(t, cs, "inbox", obj{"reader": "b", "kinds": []string{"gossip"}}, "invalid")
	mustFail(t, cs, "inbox", obj{}, "invalid")
	mustFail(t, cs, "inbox", obj{"reader": "b", "lane": "broadcast"}, "invalid") // no lane argument in s1
}

func TestInboxToolLongPollWakes(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs, writer := h.session(h.node), h.session(h.node)
	type reply struct {
		got     obj
		elapsed time.Duration
	}
	done := make(chan reply, 1)
	go func() {
		start := time.Now()
		res, err := call(cs, "inbox", obj{"reader": "b", "wait_seconds": 20})
		if err != nil {
			done <- reply{}
			return
		}
		m, _ := res.StructuredContent.(obj)
		done <- reply{m, time.Since(start)}
	}()
	time.Sleep(300 * time.Millisecond)
	mustOK(t, writer, "send", taskArgs("a", "aa-1", "b"))
	select {
	case r := <-done:
		msgs, _ := r.got["messages"].([]any)
		if len(msgs) != 1 || r.elapsed > 5*time.Second {
			t.Errorf("inbox = %v after %v, want the message within a second of the commit", r.got, r.elapsed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the waiting inbox call was not woken by a send")
	}
}

func TestThreadTool(t *testing.T) {
	h := newHarness(t).registerCrews()
	cs := h.session(h.node)
	mustOK(t, cs, "send", taskArgs("a", "aa-1", "b"))
	mustOK(t, cs, "send", shortArgs("ack", "b", "aa-1@1", "got it"))
	got := mustOK(t, cs, "thread", obj{"id": "aa-1"})
	eq(t, "threads", len(got["threads"].([]any)), 1)
	eq(t, "root id", at(got, "threads", 0, "root", "id"), "aa-1")
	eq(t, "state", at(got, "threads", 0, "state"), "acked")
	eq(t, "replies", len(at(got, "threads", 0, "replies").([]any)), 1)
	eq(t, "reply kind", at(got, "threads", 0, "replies", 0, "kind"), "ack")
	byScope := mustOK(t, cs, "thread", obj{"scope": "repo#1"})
	eq(t, "by scope", len(byScope["threads"].([]any)), 1)
	eq(t, "by scope: replies and reply_count", []any{at(byScope, "threads", 0, "replies"), at(byScope, "threads", 0, "reply_count")}, []any{[]any{}, json.Number("1")})
	eq(t, "by id: reply_count", at(got, "threads", 0, "reply_count"), json.Number("1"))
	eq(t, "an unused scope is an empty list", mustOK(t, cs, "thread", obj{"scope": "none"})["threads"], []any{})
	mustFail(t, cs, "thread", obj{"id": "aa-9"}, "not_found")
	mustFail(t, h.session(h.other), "thread", obj{"id": "aa-1"}, "not_found") // another crew's id
	mustFail(t, cs, "thread", obj{}, "invalid")
	mustFail(t, cs, "thread", obj{"id": "aa-1", "scope": "repo#1"}, "invalid")
}

// The crew tools are for a bus whose MCP listener only sessions on its own host reach (slice s1:
// their free text is stored with no containment gate). They are off unless the operator turns them on.
func TestCrewToolsAreOffUnlessEnabled(t *testing.T) {
	h := newHarness(t, func(c *web.Config) { c.CrewTools = false }).registerCrews()
	cs := h.session(h.node)
	eq(t, "node tools with the crew tools off", toolNames(t, cs), []string{"answers", "item", "post", "relay", "reply", "status_push"})
	for _, name := range []string{"send", "inbox", "thread"} {
		unknownTool(t, cs, name)
	}
	on := newHarness(t)
	eq(t, "node tools with them on", toolNames(t, on.session(on.node)), nodeTools)
}

func TestCrewToolsAreTheNodesOnly(t *testing.T) {
	h := newHarness(t).registerCrews()
	for _, name := range []string{"send", "inbox", "thread"} {
		unknownTool(t, h.session(h.duet), name)
		unknownTool(t, h.session(h.desk), name)
	}
}
