package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/busclient"
	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
	"github.com/Exploded-views/yo-human/internal/hosted/policy"
	"github.com/Exploded-views/yo-human/internal/hosted/web"
)

// startRealCrewBus is startRealBus with the crew tools on (YH_CREW_TOOLS=on) and two sessions
// registered for the node token's crew: lead (prefix aa) and me (prefix bb).
func startRealCrewBus(t *testing.T) (url, token string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(dir, "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	for _, r := range []bus.Registered{
		{Session: "lead", Crew: "crew", Prefix: "aa", Role: bus.RoleLead},
		{Session: "me", Crew: "crew", Prefix: "bb", Role: bus.RoleMember},
	} {
		if err := d.SetRegistry(r); err != nil {
			t.Fatal(err)
		}
	}
	tok, hash, err := auth.Mint(auth.PrefixNode)
	if err != nil {
		t.Fatal(err)
	}
	b := bus.New(d, time.Now, bus.Limits{LinkHosts: []string{"github.com"}, Policy: policy.Policy{V: 1}})
	h := web.New(b, auth.NewVerifier(nodeTokens{hash}, time.Now, 15*time.Minute), web.Config{
		PublicURL: "https://" + realBusHost, ApproveOrigin: "https://approve.example.com", ToolDeadline: 5 * time.Second,
		Approve: http.NotFoundHandler(), CrewTools: true,
	}, http.NotFoundHandler())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = realBusHost
		h.MCP.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, tok
}

// A task to a crewmate, the crewmate's inbox, an ack and the thread, end to end against the real
// handler: the wire shape the CLI speaks is the one the bus serves.
func TestCrewCommandsAgainstTheRealBus(t *testing.T) {
	url, token := startRealCrewBus(t)
	s := newSandbox(t)
	t.Setenv("YH_BUS_URL", url)
	t.Setenv("YH_BUS_TOKEN", token)
	t.Setenv("YH_BUS_SESSION", "")

	ok := func(args ...string) map[string]any {
		t.Helper()
		r := s.do("", args...)
		if r.code != ExitOK || r.err != "" {
			t.Fatalf("%s: %+v", args[0], r)
		}
		return oneObject(t, r.out)
	}

	sent := ok("send", "--hosted", "--as", "lead", "--kind", "task", "--id", "aa-1", "--rev", "1", "--to", "me", "--needs", "none",
		"--due", "2026-10-28T10:30:00Z", "--eta", "2026-10-28T11:30:00Z", "--scope", "repo#1", "--body", "do the thing")
	has(t, "send", sent, map[string]any{"v": 1.0, "outcome": "created", "message.id": "aa-1", "message.writer": "lead", "message.to": "me", "message.state": "open"})
	has(t, "send again", ok("send", "--hosted", "--as", "lead", "--kind", "task", "--id", "aa-1", "--rev", "1", "--to", "me", "--needs", "none",
		"--due", "2026-10-28T10:30:00Z", "--eta", "2026-10-28T11:30:00Z", "--scope", "repo#1", "--body", "do the thing"), map[string]any{"outcome": "unchanged"})

	// The crewmate reads it (the session from the environment), and nothing moves until it acks.
	t.Setenv("YH_BUS_SESSION", "me")
	box := ok("inbox", "--hosted", "--wait", "0")
	has(t, "inbox", box, map[string]any{"v": 1.0, "messages.0.id": "aa-1", "messages.0.body": "do the thing"})
	has(t, "inbox filtered by kind", ok("inbox", "--hosted", "--kinds", "ask,info"), map[string]any{"messages": []any{}})
	has(t, "inbox filtered by scope", ok("inbox", "--hosted", "--scope", "repo#1"), map[string]any{"messages.0.id": "aa-1"})

	// A short kind: --re, and no id or rev; the bus defaults the recipient to the task's writer.
	acked := ok("send", "--hosted", "--kind", "ack", "--re", "aa-1@1", "--body", "got it")
	has(t, "ack", acked, map[string]any{"outcome": "created", "message.kind": "ack", "message.to": "lead", "message.writer": "me"})
	has(t, "ack again", ok("send", "--hosted", "--kind", "ack", "--re", "aa-1@1", "--body", "got it"), map[string]any{"outcome": "unchanged"})

	th := ok("thread", "--hosted", "--id", "aa-1")
	has(t, "thread", th, map[string]any{"threads.0.root.id": "aa-1", "threads.0.state": "acked", "threads.0.reply_count": 1.0, "threads.0.replies.0.kind": "ack"})
	has(t, "thread by scope", ok("thread", "--hosted", "--scope", "repo#1"), map[string]any{"threads.0.root.id": "aa-1", "threads.0.reply_count": 1.0})

	// Acking the cursor moves it: the read after it is empty, and a short wait ends empty.
	ok("inbox", "--hosted", "--ack", fmt.Sprint(box["next"]))
	has(t, "inbox after the ack", ok("inbox", "--hosted", "--wait", "1"), map[string]any{"messages": []any{}})
}

// The bus's own refusals reach the CLI by name, with what is valid on stderr.
func TestCrewRefusalsFromTheRealBus(t *testing.T) {
	url, token := startRealCrewBus(t)
	s := newSandbox(t)
	t.Setenv("YH_BUS_URL", url)
	t.Setenv("YH_BUS_TOKEN", token)
	t.Setenv("YH_BUS_SESSION", "")

	info := func(session, id, rev string, more ...string) result {
		return s.do("", append([]string{"send", "--hosted", "--as", session, "--kind", "info", "--id", id, "--rev", rev, "--to", "lead", "--needs", "none", "--body", "x"}, more...)...)
	}
	info("me", "bb-1", "2").okLine(t, "first send")
	info("me", "bb-1", "1").fails(t, "stale_revision", ExitFailed, "bus stale_revision")
	info("me", "aa-1", "1").fails(t, "prefix_not_writer", ExitFailed, "bus prefix_not_writer")
	info("me", "bb-2", "1", "--by", "owner").fails(t, "reserved_by", ExitFailed, "bus reserved_by")
	info("nobody", "cc-1", "1").fails(t, "unregistered writer", ExitFailed, "bus forbidden")
	// invalid: the bus names the field, and the CLI exits 64 without checking it itself.
	s.do("", "send", "--hosted", "--as", "me", "--kind", "task", "--id", "bb-3", "--rev", "1", "--to", "lead").fails(t, "task with no body", ExitUsage, "bus invalid")
	s.do("", "send", "--hosted", "--as", "me", "--kind", "info", "--id", "bb-3", "--rev", "1", "--to", "lead", "--needs", "none", "--body", "two\nlines").
		fails(t, "multi-line body", ExitUsage, "bus invalid")
	s.do("", "thread", "--hosted", "--id", "zz-9").fails(t, "no such thread", ExitFailed, "bus not_found")
}

// When the bus refuses a call's arguments, the CLI exits 64 and passes the bus's own valid and fix
// lines through unchanged, whatever they say. They are compared with what the same bus returns to
// a direct client, so the test does not depend on the bus's wording.
func TestCallOfInboxWithAnUnknownArgumentPassesTheBusTextThrough(t *testing.T) {
	url, token := startRealCrewBus(t)
	s := newSandbox(t)
	t.Setenv("YH_BUS_URL", url)
	t.Setenv("YH_BUS_TOKEN", token)
	args := map[string]any{"reader": "me", "bogus": 1}
	c, err := busclient.New(url, token, 5*time.Second)
	expect(t, err == nil, "client: %v", err)
	_, err = c.Call(context.Background(), "inbox", args)
	var be *busclient.Error
	expect(t, errors.As(err, &be) && be.Code == "invalid" && be.Valid != "" && be.Fix != "", "the bus's refusal = %v", err)
	r := s.do("", "call", "--hosted", "inbox", "--args-json", `{"reader":"me","bogus":1}`)
	r.fails(t, "unknown argument", ExitUsage, "bus invalid")
	mustContain(t, "problem", r.err, "\nvalid: "+be.Valid+"\n", "\nfix: "+be.Fix+"\n")
}
