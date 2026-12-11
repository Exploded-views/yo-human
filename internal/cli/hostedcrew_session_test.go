package cli

import (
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
	b := newFakeBus(t, busError("forbidden"))
	s := crewSandbox(t, b)
	r := s.do("", "send", "--hosted", "--kind", "info")
	r.fails(t, "send with no session, refused by the bus", ExitFailed, "forbidden")
	mustContain(t, "stderr", r.err, "error: ", "fix: what to do")
	if n := len(b.seen()); n != 1 {
		t.Errorf("the bus saw %d calls, want 1", n)
	}
}
