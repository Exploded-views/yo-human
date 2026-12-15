package cli

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// callExitCase is one way yo-human call --hosted send can fail: how the bus answers (or that it is
// gone, or the args are bad), the exit code the CLI gives it, and a word the error line must carry.
type callExitCase struct {
	name  string
	reply func(busCall, http.ResponseWriter)
	down  bool // the bus is closed before the call
	args  string
	code  int
	say   string
	reach bool // the call reaches the bus
}

func callExitCases() []callExitCase {
	const ok = `{"kind":"status"}`
	return []callExitCase{
		{"invalid", busError("invalid"), false, ok, ExitUsage, "invalid", true},
		{"internal", busError("internal"), false, ok, ExitInternal, "internal", true},
		{"forbidden", busError("forbidden"), false, ok, ExitFailed, "forbidden", true},
		{"excluded_action", busError("excluded_action"), false, ok, ExitFailed, "excluded_action", true},
		{"standing", busError("standing"), false, ok, ExitFailed, "standing", true},
		{"not_approvable", busError("not_approvable"), false, ok, ExitFailed, "not_approvable", true},
		{"not_found", busError("not_found"), false, ok, ExitFailed, "not_found", true},
		{"stale_revision", busError("stale_revision"), false, ok, ExitFailed, "stale_revision", true},
		{"prefix_not_writer", busError("prefix_not_writer"), false, ok, ExitFailed, "prefix_not_writer", true},
		{"reserved_by", busError("reserved_by"), false, ok, ExitFailed, "reserved_by", true},
		{"code from the future", busError("a_code_from_the_future"), false, ok, ExitFailed, "a_code_from_the_future", true},
		{"unknown tool", rpcUnknownTool, false, ok, ExitFailed, "unknown_tool", true},
		{"http 401", httpStatus(401), false, ok, ExitConfig, "unauthorized", true},
		{"http 403", httpStatus(403), false, ok, ExitConfig, "unauthorized", true},
		{"http 500", httpStatus(500), false, ok, ExitFailed, "bus unreachable", true},
		{"garbage answer", garbageReply, false, ok, ExitInternal, "protocol", true},
		{"empty answer", func(busCall, http.ResponseWriter) {}, false, ok, ExitInternal, "protocol", true},
		{"no result", noResultReply, false, ok, ExitInternal, "protocol", true},
		{"bus closed", structured(`{"v":1}`), true, ok, ExitFailed, "bus unreachable", false},
		{"args are a list", structured(`{"v":1}`), false, `[1]`, ExitUsage, "JSON object", false},
		{"args are text", structured(`{"v":1}`), false, `nope`, ExitUsage, "JSON object", false},
	}
}

func noResultReply(_ busCall, w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
}

// A refusal or an error of any kind never exits 0, prints nothing on stdout and says why on stderr.
func TestCallExitsNonZeroOnEveryRefusal(t *testing.T) {
	for _, c := range callExitCases() {
		t.Run(c.name, func(t *testing.T) {
			b := newFakeBus(t, c.reply)
			s := hostedSandbox(t, b)
			if c.down {
				b.srv.Close()
			}
			r := s.do("", "call", "--hosted", "send", "--args-json", c.args)
			expect(t, r.code != ExitOK, "exit code is 0 for %s", c.name)
			expect(t, r.code == c.code, "exit code = %d, want %d: %+v", r.code, c.code, r)
			expect(t, r.out == "", "stdout is not empty: %q", r.out)
			mustContain(t, c.name+" stderr", r.err, "error: ", c.say)
			if !c.reach {
				expect(t, len(b.seen()) == 0, "a call that cannot succeed reached the bus")
			}
		})
	}
}

// A call that times out may have stored a send: it exits 70 with the send note, never 0.
func TestCallExitsNonZeroOnTimeout(t *testing.T) {
	old := hostedTimeout
	hostedTimeout = 50 * time.Millisecond
	t.Cleanup(func() { hostedTimeout = old })
	release := make(chan struct{})
	b := newFakeBus(t, func(busCall, http.ResponseWriter) { <-release })
	t.Cleanup(func() { close(release) })
	s := hostedSandbox(t, b)
	r := s.do("", "call", "--hosted", "send", "--args-json", `{"kind":"status"}`)
	expect(t, r.code == ExitInternal && r.out == "", "timeout = %+v", r)
	mustContain(t, "stderr", r.err, "error: ", "timeout", "may have been stored")
}

// Only a structured answer exits 0, and it prints one JSON line.
func TestCallExitsZeroOnlyOnSuccess(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"outcome":"created"}`))
	s := hostedSandbox(t, b)
	r := s.do("", "call", "--hosted", "send", "--args-json", `{"kind":"status"}`)
	expect(t, r.code == ExitOK, "exit code = %d, want 0: %+v", r.code, r)
	expect(t, r.out == `{"v":1,"outcome":"created"}`+"\n", "stdout = %q", r.out)
	expect(t, r.err == "" && strings.Count(r.out, "\n") == 1, "stderr = %q", r.err)
	expect(t, b.one(t).tool == "send", "the bus saw the wrong tool")
}
