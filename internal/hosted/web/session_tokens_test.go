package web_test

import (
	"slices"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// Per-session tokens over MCP: the sender and the reader come from the token, so the tools no
// longer require writer or reader, and a message says whether its writer was proven.

// sessionToken mints a node token bound to session in crew, and records the registry row the
// verifier reads. registerCrews puts the same rows in the bus's database.
func (h *harness) sessionToken(session string) string {
	h.t.Helper()
	token, hash := mint(h.t, auth.PrefixNode)
	h.tokens.nodes[hash] = bus.Node{Name: session, Swarm: "crew", Session: session}
	h.tokens.sessions[session] = bus.Registered{Session: session, Crew: "crew", Prefix: session + session, Role: bus.RoleMember}
	return token
}

// requiredFields lists the fields a node tool's input schema requires.
func requiredFields(t *testing.T, h *harness, tool string) (required []string, props map[string]any) {
	t.Helper()
	for tl, err := range h.session(h.node).Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tl.Name != tool {
			continue
		}
		schema, _ := tl.InputSchema.(obj)
		list, _ := schema["required"].([]any)
		for _, r := range list {
			s, _ := r.(string)
			required = append(required, s)
		}
		props, _ = schema["properties"].(obj)
		return required, props
	}
	t.Fatalf("no %s tool", tool)
	return nil, nil
}

func TestCrewSendSchemaWriterOptional(t *testing.T) {
	required, props := requiredFields(t, newHarness(t), "send")
	if slices.Contains(required, "writer") {
		t.Errorf("send requires %v, want writer optional (a session token supplies it)", required)
	}
	if _, ok := props["writer"]; !ok {
		t.Error("send has no writer property: a crew token still names its writer")
	}
	if !slices.Contains(required, "kind") {
		t.Errorf("send requires %v, want kind still required", required)
	}
}

func TestCrewInboxSchemaReaderOptional(t *testing.T) {
	required, props := requiredFields(t, newHarness(t), "inbox")
	if slices.Contains(required, "reader") {
		t.Errorf("inbox requires %v, want reader optional (a session token supplies it)", required)
	}
	if _, ok := props["reader"]; !ok {
		t.Error("inbox has no reader property: a crew token still names its reader")
	}
}

func TestCrewMessageWireHasWriterVerified(t *testing.T) {
	h := newHarness(t).registerCrews()
	sess := h.session(h.sessionToken("a"))
	crew := h.session(h.node)

	mustOK(t, sess, "send", taskArgs("a", "aa-1", "b")) // proven by a's session token
	mustOK(t, crew, "send", taskArgs("b", "bb-1", "a")) // only named, with the crew token

	forB := mustOK(t, crew, "inbox", obj{"reader": "b"})
	eq(t, "inbox of b: aa-1 writer_verified", at(forB, "messages", 0, "writer_verified"), true)
	forA := mustOK(t, sess, "inbox", obj{"reader": "a"})
	eq(t, "inbox of a: bb-1 writer_verified", at(forA, "messages", 0, "writer_verified"), false)

	eq(t, "thread aa-1 root", at(mustOK(t, crew, "thread", obj{"id": "aa-1"}), "threads", 0, "root", "writer_verified"), true)
	eq(t, "thread bb-1 root", at(mustOK(t, crew, "thread", obj{"id": "bb-1"}), "threads", 0, "root", "writer_verified"), false)

	mustOK(t, sess, "send", shortArgs("ack", "a", "bb-1@1", "got it"))
	reply := mustOK(t, crew, "thread", obj{"id": "bb-1"})
	eq(t, "a reply's writer_verified", at(reply, "threads", 0, "replies", 0, "writer_verified"), true)
}
