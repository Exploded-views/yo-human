package cli

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// crewSandbox is a hostedSandbox with no session in the environment.
func crewSandbox(t *testing.T, b *fakeBus) *sandbox {
	t.Helper()
	s := hostedSandbox(t, b)
	t.Setenv("YH_BUS_SESSION", "")
	return s
}

func TestHostedSendMapsEveryFlag(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"outcome":"created","message":{"id":"me-1"}}`))
	s := crewSandbox(t, b)
	r := s.do("", "send", "--hosted", "--as", "me", "--kind", "task", "--id", "me-1", "--rev", "2", "--to", "lead", "--scope", "repo#1",
		"--needs", "owner", "--class", "D", "--due", "2026-10-28T10:30:00Z", "--eta", "2026-10-28T11:30:00Z", "--re", "x-1@1", "--dep", "a@1,b@2",
		"--sup", "me-1@1", "--model", "opus", "--by", "me", "--via", "me", "--body", "do it", "--detail", "line one\nline two")
	expect(t, r.code == ExitOK && r.out == `{"v":1,"outcome":"created","message":{"id":"me-1"}}`+"\n" && r.err == "", "send: %+v", r)
	want := map[string]any{"writer": "me", "kind": "task", "id": "me-1", "rev": num("2"), "to": "lead", "scope": "repo#1", "needs": "owner",
		"class": "D", "due": "2026-10-28T10:30:00Z", "eta": "2026-10-28T11:30:00Z", "re": "x-1@1", "dep": "a@1,b@2", "sup": "me-1@1",
		"model": "opus", "by": "me", "via": "me", "body": "do it", "detail": "line one\nline two"}
	c := b.one(t)
	expect(t, c.tool == "send" && reflect.DeepEqual(c.args, want), "send call = %s %v, want send %v", c.tool, c.args, want)
	expect(t, c.path == "/mcp" && c.auth == "Bearer "+busToken, "path %q", c.path)
}

func TestHostedSendTakesTheSessionFromTheEnvironmentAndSendsOnlyWhatIsGiven(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	t.Setenv("YH_BUS_SESSION", "envsession")
	s.do("", "send", "--hosted", "--kind", "ack", "--re", "a-1@1", "--rev", "0", "--body", "").okLine(t, "env session")
	s.do("", "send", "--hosted", "--as", "flagsession", "--kind", "ack", "--re", "a-1@1").okLine(t, "--as wins")
	got := b.seen()
	if len(got) != 2 {
		t.Fatalf("the bus saw %d calls, want 2", len(got))
	}
	want := []map[string]any{
		{"writer": "envsession", "kind": "ack", "re": "a-1@1", "rev": num("0")},
		{"writer": "flagsession", "kind": "ack", "re": "a-1@1"},
	}
	for i, w := range want {
		expect(t, reflect.DeepEqual(got[i].args, w), "call %d args = %v, want %v (absent and empty flags are not sent)", i, got[i].args, w)
	}
}

func TestHostedSendBodyRules(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, "body.txt"), "from a file")
	write(t, filepath.Join(cwd, "detail.txt"), "detail\nfrom a file")
	base := []string{"send", "--hosted", "--as", "me", "--kind", "info"}
	s.do("", append(base, "--body-file", "body.txt", "--detail-file", "detail.txt")...).okLine(t, "files")
	s.do("piped body", append(base, "--body", "-")...).okLine(t, "body on stdin")
	got := b.seen()
	expect(t, len(got) == 2 && got[0].args["body"] == "from a file" && got[0].args["detail"] == "detail\nfrom a file" && got[1].args["body"] == "piped body", "calls = %+v", got)
	s.do("", append(base, "--body", "x", "--body-file", "body.txt")...).fails(t, "both bodies", ExitUsage, "were both given")
	s.do("", append(base, "--detail", "x", "--detail-file", "detail.txt")...).fails(t, "both details", ExitUsage, "were both given")
	s.do("", append(base, "--body-file", "missing.txt")...).fails(t, "missing file", ExitUsage, "cannot be opened")
	s.do("", append(base, "--detail-file", "missing.txt")...).fails(t, "missing detail file", ExitUsage, "cannot be opened")
	s.do("", append(base, "--body", strings.Repeat("x", maxBodyBytes+1))...).fails(t, "too long", ExitUsage, "too long")
	expect(t, len(b.seen()) == 2, "a refused send reached the bus")
}

// The bus names the field it refuses, so the CLI sends a multi-line body and a bad kind as they are.
func TestHostedSendLeavesValidationToTheBus(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	s.do("", "send", "--hosted", "--as", "me", "--kind", "not-a-kind", "--id", "bad id", "--body", "two\nlines").okLine(t, "unvalidated")
	c := b.one(t)
	want := map[string]any{"writer": "me", "kind": "not-a-kind", "id": "bad id", "body": "two\nlines"}
	expect(t, reflect.DeepEqual(c.args, want), "args = %v, want %v", c.args, want)
}

func TestHostedSendRefusals(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	s.do("", "send", "--hosted", "--kind", "info").fails(t, "no session", ExitUsage, "--as")
	s.do("", "send", "--hosted", "--kind", "info").fails(t, "no session names the env", ExitUsage, "YH_BUS_SESSION")
	s.do("", "send", "--hosted", "--as", "me", "--kind", "info", "--rev", "x").fails(t, "rev text", ExitUsage, "error: ")
	s.do("", "send", "--hosted", "--as", "me", "--kind", "info", "--rev", "1.5").fails(t, "rev fraction", ExitUsage, "error: ")
	s.do("", "send", "--hosted", "--as", "me", "--kind", "info", "extra").fails(t, "positional", ExitUsage, "takes no arguments")
	s.do("", "send", "--hosted", "--as", "me", "--bogus", "x").fails(t, "unknown flag", ExitUsage, "flag it does not know")
	s.do("", "send", "--as", "me", "--kind", "info").fails(t, "no --hosted", ExitUsage, "only the hosted target exists for send; pass --hosted")
	s.do("", "send", "--hosted", "--as", "caf\xe9", "--kind", "info").fails(t, "session not UTF-8", ExitUsage, "not valid UTF-8")
	s.do("", "send", "--hosted", "--as", "me", "--kind", "caf\xe9").fails(t, "kind not UTF-8", ExitUsage, "--kind is not valid UTF-8")
	t.Setenv("YH_BUS_SESSION", "caf\xe9")
	s.do("", "send", "--hosted", "--kind", "info").fails(t, "env session not UTF-8", ExitUsage, "not valid UTF-8")
	expect(t, len(b.seen()) == 0, "a refused send reached the bus")
}

func TestHostedInboxMapsEveryFlag(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"messages":[],"next":0,"resume":0}`))
	s := crewSandbox(t, b)
	s.do("", "inbox", "--hosted", "--as", "me", "--since", "5", "--ack", "4", "--wait", "25", "--kinds", "task,ask", "--scope", "repo#1").okLine(t, "inbox")
	t.Setenv("YH_BUS_SESSION", "envme")
	s.do("", "inbox", "--hosted").okLine(t, "bare inbox")
	s.do("", "inbox", "--hosted", "--since", "0", "--ack", "0", "--wait", "0", "--kinds", "info").okLine(t, "zeros")
	got := b.seen()
	if len(got) != 3 {
		t.Fatalf("the bus saw %d calls, want 3", len(got))
	}
	want := []map[string]any{
		{"reader": "me", "since": num("5"), "ack": num("4"), "wait_seconds": num("25"), "kinds": []any{"task", "ask"}, "scope": "repo#1"},
		{"reader": "envme"},
		{"reader": "envme", "since": num("0"), "ack": num("0"), "wait_seconds": num("0"), "kinds": []any{"info"}},
	}
	for i, w := range want {
		expect(t, got[i].tool == "inbox" && reflect.DeepEqual(got[i].args, w), "call %d = %s %v, want inbox %v", i, got[i].tool, got[i].args, w)
	}
}

func TestHostedInboxRefusals(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	s.do("", "inbox", "--hosted").fails(t, "no session", ExitUsage, "YH_BUS_SESSION")
	for _, bad := range [][]string{{"--wait", "26"}, {"--wait", "-1"}, {"--wait", "x"}, {"--since", "x"}, {"--ack", "x"}} {
		s.do("", append([]string{"inbox", "--hosted", "--as", "me"}, bad...)...).fails(t, strings.Join(bad, " "), ExitUsage, "error: ")
	}
	s.do("", "inbox", "--hosted", "--as", "me", "--wait", "26").fails(t, "wait bound", ExitUsage, "0 to 25")
	s.do("", "inbox", "--hosted", "--as", "me", "--kinds", "caf\xe9").fails(t, "kinds not UTF-8", ExitUsage, "not valid UTF-8")
	s.do("", "inbox", "--hosted", "--as", "me", "--scope", "caf\xe9").fails(t, "scope not UTF-8", ExitUsage, "--scope is not valid UTF-8")
	s.do("", "inbox", "--hosted", "--as", "me", "extra").fails(t, "positional", ExitUsage, "takes no arguments")
	expect(t, len(b.seen()) == 0, "a refused inbox reached the bus")
}

// The wait the inbox asks for lengthens its timeout, as answers' does.
func TestHostedInboxKeepsItsWait(t *testing.T) {
	old := hostedTimeout
	hostedTimeout = 100 * time.Millisecond
	t.Cleanup(func() { hostedTimeout = old })
	b := newFakeBus(t, func(c busCall, w http.ResponseWriter) {
		time.Sleep(400 * time.Millisecond)
		structured(`{"v":1,"messages":[],"next":0,"resume":0}`)(c, w)
	})
	s := crewSandbox(t, b)
	s.do("", "inbox", "--hosted", "--as", "me", "--wait", "1").okLine(t, "inbox with a wait")
	s.do("", "inbox", "--hosted", "--as", "me").fails(t, "inbox without one", ExitInternal, "timeout")
}

func TestHostedThread(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"threads":[]}`))
	s := crewSandbox(t, b)
	s.do("", "thread", "--hosted", "--id", "me-1").okLine(t, "by id")
	s.do("", "thread", "--hosted", "--scope", "repo#1").okLine(t, "by scope")
	got := b.seen()
	if len(got) != 2 {
		t.Fatalf("the bus saw %d calls, want 2", len(got))
	}
	want := []map[string]any{{"id": "me-1"}, {"scope": "repo#1"}}
	for i, w := range want {
		expect(t, got[i].tool == "thread" && reflect.DeepEqual(got[i].args, w), "call %d = %s %v, want thread %v", i, got[i].tool, got[i].args, w)
	}
}

func TestHostedThreadWantsExactlyOneOfIDAndScope(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	s.do("", "thread", "--hosted").fails(t, "neither", ExitUsage, "exactly one")
	s.do("", "thread", "--hosted", "--id", "a", "--scope", "b").fails(t, "both", ExitUsage, "exactly one")
	s.do("", "thread", "--hosted", "--id", "").fails(t, "empty id", ExitUsage, "exactly one")
	s.do("", "thread", "--hosted", "--id", "caf\xe9").fails(t, "id not UTF-8", ExitUsage, "not valid UTF-8")
	s.do("", "thread", "--hosted", "--scope", "caf\xe9").fails(t, "scope not UTF-8", ExitUsage, "not valid UTF-8")
	s.do("", "thread", "--hosted", "--id", "a", "extra").fails(t, "positional", ExitUsage, "takes no arguments")
	expect(t, len(b.seen()) == 0, "a refused thread reached the bus")
}

// A thread needs no session: it reads by id or scope, within the token's crew.
func TestHostedThreadNeedsNoSession(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"threads":[]}`))
	s := crewSandbox(t, b)
	s.do("", "thread", "--hosted", "--id", "me-1").okLine(t, "no session")
	expect(t, len(b.one(t).args) == 1, "thread sent more than its one argument")
}

func TestCrewCommandsNeedTheHostedFlag(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := crewSandbox(t, b)
	for _, args := range [][]string{{"inbox", "--as", "me"}, {"thread", "--id", "a"}} {
		s.do("", args...).fails(t, args[0], ExitUsage, "only the hosted target exists for "+args[0]+"; pass --hosted")
	}
	expect(t, len(b.seen()) == 0, "a call without --hosted reached the bus")
}

// The crew tools' own error codes are refusals (69), named as the bus names them; a stale revision
// carries the current rev in valid, which reaches stderr.
func TestHostedCrewErrorCodesExit69(t *testing.T) {
	for _, code := range []string{"prefix_not_writer", "reserved_by", "stale_revision"} {
		b := newFakeBus(t, busError(code))
		s := crewSandbox(t, b)
		r := s.do("", "send", "--hosted", "--as", "me", "--kind", "info", "--id", "me-1", "--rev", "1")
		r.fails(t, code, ExitFailed, "bus "+code)
		mustContain(t, code+" stderr", r.err, "error: ", "valid: what is valid", "fix: ")
	}
	b := newFakeBus(t, func(_ busCall, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"stale_revision","what":"rev 1 is older","valid":"rev 3 or higher","fix":"send rev 3"}}}}`)
	})
	s := crewSandbox(t, b)
	r := s.do("", "send", "--hosted", "--as", "me", "--kind", "info", "--id", "me-1", "--rev", "1")
	r.fails(t, "stale_revision", ExitFailed, "bus stale_revision")
	mustContain(t, "stale_revision stderr", r.err, "valid: rev 3 or higher")
}

func TestCrewVerbsNeverPrintTheToken(t *testing.T) {
	echo := func(c busCall, w http.ResponseWriter) {
		switch c.args["scope"] {
		case "status":
			w.WriteHeader(500)
			_, _ = io.WriteString(w, c.auth)
		case "garbage":
			_, _ = io.WriteString(w, "not json "+c.auth)
		case "rpc":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool `+c.auth+`"}}`)
		case "iserror":
			body := `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"forbidden","what":"` + c.auth +
				`","valid":"` + c.auth + `","fix":"` + c.auth + `"}}}}`
			_, _ = io.WriteString(w, body)
		case "result":
			structured(`{"v":1,"echo":"`+c.auth+`"}`)(c, w)
		default:
			structured(`{"v":1}`)(c, w)
		}
	}
	b := newFakeBus(t, echo)
	s := crewSandbox(t, b)
	verbs := map[string][]string{
		"send":   {"send", "--hosted", "--as", "me", "--kind", "info"},
		"inbox":  {"inbox", "--hosted", "--as", "me"},
		"thread": {"thread", "--hosted"},
	}
	for verb, base := range verbs {
		for _, scope := range []string{"status", "garbage", "rpc", "fine", "iserror", "result"} {
			for _, extra := range [][]string{nil, {"--json"}} {
				args := append(append([]string{}, base...), "--scope", scope)
				r := s.do("", append(args, extra...)...)
				mustNotContain(t, verb+" output for "+scope, r.out+r.err, busToken, "FAKE_NODE_TOKEN")
			}
		}
		r := s.do("", append(append([]string{}, base...), "--scope", "result")...)
		mustContain(t, verb+" with a result that echoes the token", r.out, "[redacted]")
	}
}

func TestCrewVerbsAreInTheHelp(t *testing.T) {
	s := newSandbox(t)
	r := s.do("", "help")
	mustContain(t, "usage", r.out, "send --hosted", "inbox --hosted", "thread --hosted")
	for verb, want := range map[string]string{"send": "--body-file", "inbox": "--kinds", "thread": "--scope"} {
		r := s.do("", verb, "--help")
		expect(t, r.code == ExitOK && strings.HasPrefix(r.out, "usage: yo-human "+verb+" --hosted") && strings.Contains(r.out, want) && r.err == "",
			"%s --help: %+v; want its own usage, with %s", verb, r, want)
	}
}
