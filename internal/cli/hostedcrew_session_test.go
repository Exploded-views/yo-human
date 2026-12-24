package cli

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// With a session token the bus knows the session, so --as and YH_BUS_SESSION are optional: the CLI
// sends no writer or reader when none is named, and the bus decides (a crew token is refused there).

func TestSendWithoutSessionSendsNoWriter(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	s.do("", "send", "--hosted", "--kind", "ack", "--re", "a-1@1").okLine(t, "send with no session")
	c := b.one(t)
	if _, has := c.args["writer"]; has || c.tool != "send" {
		t.Errorf("call = %s %v, want a send with no writer argument", c.tool, c.args)
	}
}

func TestInboxWithoutSessionSendsNoReader(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"messages":[],"next":0,"resume":0}`))
	s := crewSandbox(t, b)
	s.do("", "inbox", "--hosted").okLine(t, "inbox with no session")
	c := b.one(t)
	if _, has := c.args["reader"]; has || c.tool != "inbox" {
		t.Errorf("call = %s %v, want an inbox with no reader argument", c.tool, c.args)
	}
}

func TestSendEmptyAsStillRefused(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	s.do("", "send", "--hosted", "--as", "", "--kind", "info").fails(t, "send --as empty", ExitUsage, "--as is empty")
	s.do("", "inbox", "--hosted", "--as", "").fails(t, "inbox --as empty", ExitUsage, "--as is empty")
	if n := len(b.seen()); n != 0 {
		t.Errorf("a refused call reached the bus (%d calls)", n)
	}
}

// A crew token in required mode that names no session is refused by the bus, with the bus's own
// fix line; the CLI maps it as it maps any forbidden.
func TestSendWithoutSessionBusRefusalExit(t *testing.T) {
	b := newFakeBus(t, busErrorWhat("forbidden", "token"))
	s := crewSandbox(t, b)
	r := s.do("", "send", "--hosted", "--kind", "info")
	r.fails(t, "send with no session, refused by the bus", ExitFailed, "forbidden")
	mustContain(t, "stderr", r.err, "error: ", "fix: what to do")
	if n := len(b.seen()); n != 1 {
		t.Errorf("the bus saw %d calls, want 1", n)
	}
	// In required mode --as does not help, so only a session token is advised.
	mustContain(t, "stderr", r.err, "use a session token", "token create --session")
	if strings.Contains(r.err, "--as") || strings.Contains(r.err, "YH_BUS_SESSION") {
		t.Errorf("stderr %q advises --as or YH_BUS_SESSION, want only a session token", r.err)
	}
}

// busErrorWhat answers with a bus error of code whose what is exactly what.
func busErrorWhat(code, what string) func(busCall, http.ResponseWriter) {
	return func(_ busCall, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"`+code+`","what":"`+what+`","valid":"a session name","fix":"what to do"}}}}`)
	}
}

// invalidField answers with an invalid that names field, as the bus does for a missing writer or
// reader.
func invalidField(field string) func(busCall, http.ResponseWriter) {
	return busErrorWhat("invalid", field)
}

// When no session was named and the bus refuses on writer or reader, the fix still tells the user
// how to name one, and the exit code is the bus's invalid, 64.
func TestNoSessionInvalidFieldFixNamesHowToNameOne(t *testing.T) {
	for _, c := range []struct{ verb, field string }{{"send", "writer"}, {"inbox", "reader"}} {
		args := []string{c.verb, "--hosted"}
		if c.verb == "send" {
			args = append(args, "--kind", "info")
		}
		s := crewSandbox(t, newFakeBus(t, invalidField(c.field)))
		r := s.do("", args...)
		r.fails(t, c.verb+" with no session, bus invalid on "+c.field, ExitUsage, "invalid")
		mustContain(t, "stderr", r.err, "--as <session>", "YH_BUS_SESSION", "session token")
	}
}

// The hint is only for a call that named no session and was refused on that field.
func TestSessionHintOnlyWhenNoSessionNamed(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply func(busCall, http.ResponseWriter)
		args  []string
	}{
		{"session named", busErrorWhat("forbidden", "token"), []string{"send", "--hosted", "--as", "me", "--kind", "info"}},
		{"forbidden on to", busErrorWhat("forbidden", "to"), []string{"send", "--hosted", "--kind", "info", "--to", "outsider"}},
		{"invalid on another field", busErrorWhat("invalid", "writer is missing"), []string{"send", "--hosted", "--kind", "info"}},
		{"call verb, invalid writer", busErrorWhat("invalid", "writer"), []string{"call", "--hosted", "send", "--args-json", `{"kind":"info"}`}},
		{"unrelated invalid", busError("invalid"), []string{"send", "--hosted", "--kind", "info"}},
		{"unrelated code", busError("not_found"), []string{"inbox", "--hosted"}},
		{"other tool", busError("forbidden"), []string{"post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T", "--summary", ""}},
	} {
		b := newFakeBus(t, c.reply)
		s := crewSandbox(t, b)
		r := s.do("", c.args...)
		if strings.Contains(r.err, "no session was named") {
			t.Errorf("%s: stderr %q carries the session hint, want none", c.name, r.err)
		}
		if n := len(b.seen()); n != 1 {
			t.Errorf("%s: the bus saw %d calls, want 1", c.name, n)
		}
	}
}

// A session token already names its session, so a named one that is refused is to be left out.
func TestNamedSessionRefusedSaysToDropIt(t *testing.T) {
	for _, c := range []struct {
		name, field, env string
		args             []string
	}{
		{"send --as", "writer", "", []string{"send", "--hosted", "--as", "b", "--kind", "info"}},
		{"send with the environment", "writer", "b", []string{"send", "--hosted", "--kind", "info"}},
		{"inbox --as", "reader", "", []string{"inbox", "--hosted", "--as", "b"}},
		{"inbox with the environment", "reader", "b", []string{"inbox", "--hosted"}},
	} {
		s := crewSandbox(t, newFakeBus(t, busErrorWhat("forbidden", c.field)))
		t.Setenv("YH_BUS_SESSION", c.env)
		r := s.do("", c.args...)
		r.fails(t, c.name, ExitFailed, "forbidden")
		mustContain(t, c.name+" stderr", r.err, "--as", "YH_BUS_SESSION", "what to do; if your token is a session token")
	}
}

func TestCallSendNamingAWriterGetsNoFlagAdvice(t *testing.T) {
	s := crewSandbox(t, newFakeBus(t, busErrorWhat("forbidden", "writer")))
	r := s.do("", "call", "--hosted", "send", "--args-json", `{"writer":"b","kind":"info"}`)
	r.fails(t, "call send naming a writer", ExitFailed, "forbidden")
	mustNotContain(t, "stderr", r.err, "--as", "YH_BUS_SESSION")
}

// The bus's own fix for a crew token in required mode already names the session token, so the CLI
// does not say it a second time.
func TestSessionTokenIsAdvisedOnce(t *testing.T) {
	const fix = "use a session token instead of the crew's shared one; whoever runs the bus mints it: token create --session <name>"
	reply := `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"forbidden","what":"token","valid":"a session token","fix":"` + fix + `"}}}}`
	s := crewSandbox(t, newFakeBus(t, func(_ busCall, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, reply)
	}))
	r := s.do("", "send", "--hosted", "--kind", "info")
	r.fails(t, "send refused for want of a session token", ExitFailed, "forbidden")
	mustNotContain(t, "stderr", r.err, "no session was named")
	_, after, found := strings.Cut(r.err, "fix: ")
	if !found || strings.Count(after, "session token") != 1 || strings.Count(after, "token create --session") != 1 {
		t.Errorf("stderr %q, want the fix to name the session token once", r.err)
	}
}

func TestCallSendRefusedForWantOfASessionTokenSaysSo(t *testing.T) {
	s := crewSandbox(t, newFakeBus(t, busErrorWhat("forbidden", "token")))
	r := s.do("", "call", "--hosted", "send", "--args-json", `{"kind":"info"}`)
	r.fails(t, "call send, refused for want of a session token", ExitFailed, "forbidden")
	mustContain(t, "stderr", r.err, "use a session token", "token create --session")
	if strings.Contains(r.err, "--as") || strings.Contains(r.err, "YH_BUS_SESSION") {
		t.Errorf("stderr %q advises --as or YH_BUS_SESSION, want only a session token", r.err)
	}
}
