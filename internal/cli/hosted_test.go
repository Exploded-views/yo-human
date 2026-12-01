package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

const busToken = "yhn_FAKE_NODE_TOKEN_0123456789"

// busCall is one request the fake bus saw.
type busCall struct {
	path, auth, accept, contentType string
	tool                            string
	args                            map[string]any
}

// fakeBus is a bus stand-in: it records every tools/call and answers with reply.
type fakeBus struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []busCall
	reply func(c busCall, w http.ResponseWriter)
}

func structured(v string) func(busCall, http.ResponseWriter) {
	return func(_ busCall, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":`+v+`}}`)
	}
}

func busError(code string) func(busCall, http.ResponseWriter) {
	return func(_ busCall, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"`+code+`","what":"the field named","valid":"what is valid","fix":"what to do"}}}}`)
	}
}

func newFakeBus(t *testing.T, reply func(busCall, http.ResponseWriter)) *fakeBus {
	t.Helper()
	b := &fakeBus{reply: reply}
	b.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		dec := json.NewDecoder(r.Body)
		dec.UseNumber()
		_ = dec.Decode(&body)
		c := busCall{path: r.URL.Path, auth: r.Header.Get("Authorization"), accept: r.Header.Get("Accept"),
			contentType: r.Header.Get("Content-Type"), tool: body.Params.Name, args: body.Params.Arguments}
		b.mu.Lock()
		b.calls = append(b.calls, c)
		b.mu.Unlock()
		b.reply(c, w)
	}))
	t.Cleanup(b.srv.Close)
	return b
}

func (b *fakeBus) seen() []busCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]busCall(nil), b.calls...)
}

// hostedSandbox is a sandbox whose environment names the fake bus and the token.
func hostedSandbox(t *testing.T, b *fakeBus) *sandbox {
	t.Helper()
	s := newSandbox(t)
	t.Setenv("YH_BUS_URL", "")
	t.Setenv("YH_BUS_TOKEN", busToken)
	if b != nil {
		t.Setenv("YH_BUS_URL", b.srv.URL)
	}
	return s
}

// one asserts the bus saw exactly one call and returns it.
func (b *fakeBus) one(t *testing.T) busCall {
	t.Helper()
	calls := b.seen()
	if len(calls) != 1 {
		t.Fatalf("the bus saw %d calls, want 1: %+v", len(calls), calls)
	}
	return calls[0]
}

func num(n string) json.Number { return json.Number(n) }

func TestHostedPostMapsEveryFlag(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"outcome":"created","item":{"id":"i1"}}`))
	s := hostedSandbox(t, b)
	r := s.do("", "post", "--hosted", "--handle", "h1", "--kind", "question", "--severity", "high", "--urgency", "page",
		"--title", "Which port?", "--summary", "short", "--detail", "long text", "--to", "human", "--required-action", "answer it",
		"--link", "https://github.com/o/r/pull/1", "--repo", "o/r", "--ref", "12", "--action", "other")
	expect(t, r.code == ExitOK && r.out == `{"v":1,"outcome":"created","item":{"id":"i1"}}`+"\n" && r.err == "", "post: %+v", r)
	c := b.one(t)
	want := map[string]any{"handle": "h1", "kind": "question", "severity": "high", "urgency": "page", "title": "Which port?", "summary": "short",
		"detail": "long text", "to": "human", "required_action": "answer it", "link": "https://github.com/o/r/pull/1", "repo": "o/r", "ref": "12", "action": "other"}
	expect(t, c.tool == "post" && reflect.DeepEqual(c.args, want), "post call = %s %v, want post %v", c.tool, c.args, want)
	expect(t, c.path == "/mcp" && c.auth == "Bearer "+busToken, "path %q auth ok=%v", c.path, c.auth == "Bearer "+busToken)
}

func TestHostedPostLeavesAbsentFlagsUnset(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	s.do("", "post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T", "--summary", "").okLine(t, "post")
	want := map[string]any{"handle": "h1", "severity": "low", "urgency": "digest", "title": "T", "action": "none"}
	if c := b.one(t); !reflect.DeepEqual(c.args, want) {
		t.Errorf("args = %v, want %v (absent and empty flags are not sent)", c.args, want)
	}
}

// The bus refuses a post with no action; "none" is what everything but an approval takes.
func TestHostedPostActionDefaultsToNoneExceptForAnApproval(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	base := []string{"post", "--hosted", "--handle", "h", "--severity", "low", "--urgency", "digest"}
	for _, args := range [][]string{
		append(base, "--kind", "question"),
		append(base, "--kind", "approval"),
		append(base, "--kind", "approval", "--action", "merge"),
		append(base, "--kind", "question", "--action", "other"),
	} {
		s.do("", args...).okLine(t, strings.Join(args, " "))
	}
	got := b.seen()
	if len(got) != 4 {
		t.Fatalf("the bus saw %d calls, want 4", len(got))
	}
	for i, want := range []any{"none", nil, "merge", "other"} {
		expect(t, got[i].args["action"] == want, "call %d: action = %v, want %v", i, got[i].args["action"], want)
	}
}

// okLine expects exit 0, one line of JSON on stdout and nothing on stderr.
func (r result) okLine(t *testing.T, label string) {
	t.Helper()
	expect(t, r.code == ExitOK && strings.HasSuffix(r.out, "}\n") && strings.Count(r.out, "\n") == 1 && r.err == "", "%s: %+v", label, r)
}

func TestHostedPostRequiresAHandle(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	s.do("", "post", "--hosted", "--severity", "low", "--urgency", "digest", "--title", "T").fails(t, "no handle", ExitUsage, "--handle")
	s.do("", "post", "--hosted", "--handle", "", "--title", "T").fails(t, "empty handle", ExitUsage, "--handle")
	expect(t, len(b.seen()) == 0, "a post with no handle reached the bus")
}

func TestHostedCommandsNeedTheHostedFlag(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	for _, args := range [][]string{{"post", "--handle", "h"}, {"answers"}, {"item", "i1"}, {"reply", "--thread", "i"}, {"call", "post"}} {
		s.do("", args...).fails(t, args[0], ExitUsage, "only the hosted target exists for "+args[0]+"; pass --hosted")
	}
	expect(t, len(b.seen()) == 0, "a call without --hosted reached the bus")
}

func TestHostedPostDetailRules(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	base := []string{"post", "--hosted", "--handle", "h", "--severity", "low", "--urgency", "digest"}
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, "detail.txt"), "from a file")
	s.do("", append(base, "--detail-file", "detail.txt")...).okLine(t, "detail-file")
	s.do("piped detail", append(base, "--detail", "-")...).okLine(t, "detail from stdin")
	got := b.seen()
	expect(t, len(got) == 2 && got[0].args["detail"] == "from a file" && got[1].args["detail"] == "piped detail", "details = %+v", got)
	s.do("", append(base, "--detail", "x", "--detail-file", "detail.txt")...).fails(t, "both", ExitUsage, "--body and --body-file were both given")
	s.do("", append(base, "--detail-file", "missing.txt")...).fails(t, "missing file", ExitUsage, "cannot be opened")
	s.do("", append(base, "--detail", strings.Repeat("x", maxBodyBytes+1))...).fails(t, "too long", ExitUsage, "too long")
	s.do("", append(base, "--bogus", "x")...).fails(t, "unknown flag", ExitUsage, "flag it does not know")
	s.do("", append(base, "extra")...).fails(t, "positional", ExitUsage, "takes no arguments")
	expect(t, len(b.seen()) == 2, "a refused post reached the bus")
}

func TestHostedAnswersMapsAndBoundsItsFlags(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"events":[],"next":7}`))
	s := hostedSandbox(t, b)
	s.do("", "answers", "--hosted").okLine(t, "answers")
	s.do("", "answers", "--hosted", "--since", "5", "--wait", "25").okLine(t, "answers with flags")
	s.do("", "answers", "--hosted", "--since", "0", "--wait", "0").okLine(t, "answers with zeros")
	got := b.seen()
	want := []map[string]any{{}, {"since": num("5"), "wait_seconds": num("25")}, {"since": num("0"), "wait_seconds": num("0")}}
	if len(got) != 3 {
		t.Fatalf("the bus saw %d calls, want 3", len(got))
	}
	for i := range want {
		expect(t, got[i].tool == "answers" && reflect.DeepEqual(got[i].args, want[i]), "call %d = %s %v, want %v", i, got[i].tool, got[i].args, want[i])
	}
	for _, bad := range [][]string{{"--wait", "26"}, {"--wait", "-1"}, {"--wait", "1000"}, {"--since", "-1"}, {"--wait", "x"}} {
		s.do("", append([]string{"answers", "--hosted"}, bad...)...).fails(t, strings.Join(bad, " "), ExitUsage, "error: ")
	}
	s.do("", "answers", "--hosted", "extra").fails(t, "positional", ExitUsage, "takes no arguments")
	expect(t, len(b.seen()) == 3, "a refused answers reached the bus")
}

func TestHostedTimeoutAddsTheWait(t *testing.T) {
	expect(t, timeoutFor(nil) == hostedTimeout, "no wait: %s", timeoutFor(nil))
	expect(t, timeoutFor(map[string]any{"wait_seconds": 25}) == hostedTimeout+25*time.Second, "answers wait 25")
	expect(t, timeoutFor(map[string]any{"wait_seconds": num("12")}) == hostedTimeout+12*time.Second, "json wait 12")
	for _, bad := range []any{-3, 99, num("99"), num("1.5"), "7", nil} {
		d := timeoutFor(map[string]any{"wait_seconds": bad})
		expect(t, d >= hostedTimeout && d <= hostedTimeout+25*time.Second, "wait %v gave %s", bad, d)
	}
}

func TestHostedItem(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"item":{"id":"i1"}}`))
	s := hostedSandbox(t, b)
	s.do("", "item", "--hosted", "i1").okLine(t, "item")
	s.do("", "item", "i2", "--hosted").okLine(t, "item with the flag last")
	got := b.seen()
	expect(t, len(got) == 2 && got[0].tool == "item" && reflect.DeepEqual(got[0].args, map[string]any{"id": "i1"}) && got[1].args["id"] == "i2", "calls = %+v", got)
	s.do("", "item", "--hosted").fails(t, "no id", ExitUsage, "item takes one id")
	s.do("", "item", "--hosted", "a", "b").fails(t, "two ids", ExitUsage, "item takes one id")
	s.do("", "item", "--hosted", "--bogus", "a").fails(t, "bad flag", ExitUsage, "flag it does not know")
	expect(t, len(b.seen()) == 2, "a refused item reached the bus")
}

func TestHostedReply(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"message":{"id":"m1"}}`))
	s := hostedSandbox(t, b)
	s.do("", "reply", "--hosted", "--thread", "i1", "--body", "thanks", "--severity", "low", "--urgency", "digest").okLine(t, "reply")
	c := b.one(t)
	want := map[string]any{"thread_id": "i1", "body": "thanks", "severity": "low", "urgency": "digest"}
	expect(t, c.tool == "reply" && reflect.DeepEqual(c.args, want), "call = %s %v", c.tool, c.args)
	s.do("", "reply", "--hosted", "--body", "x").fails(t, "no thread", ExitUsage, "--thread")
	s.do("", "reply", "--hosted", "--thread", "i1").fails(t, "no body", ExitUsage, "--body")
	expect(t, len(b.seen()) == 1, "a refused reply reached the bus")
}

func TestHostedCall(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1,"inbox":[]}`))
	s := hostedSandbox(t, b)
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, "args.json"), `{"to":"crew","n":12345678901234567890}`)
	s.do("", "call", "--hosted", "inbox", "--args-json", `{"since":3,"wait_seconds":2,"flag":true,"list":["a"]}`).okLine(t, "args-json")
	s.do("", "call", "--hosted", "send", "--args-file", "args.json").okLine(t, "args-file")
	s.do("", "call", "--hosted", "history").okLine(t, "no args")
	s.do(`{"from":"stdin"}`, "call", "--hosted", "mute", "--args-json", "-").okLine(t, "args on stdin")
	got := b.seen()
	want := []map[string]any{
		{"since": num("3"), "wait_seconds": num("2"), "flag": true, "list": []any{"a"}},
		{"to": "crew", "n": num("12345678901234567890")},
		{},
		{"from": "stdin"},
	}
	if len(got) != 4 {
		t.Fatalf("the bus saw %d calls, want 4", len(got))
	}
	for i, w := range want {
		expect(t, reflect.DeepEqual(got[i].args, w), "call %d args = %v, want %v", i, got[i].args, w)
	}
	expect(t, got[0].tool == "inbox" && got[1].tool == "send" && got[2].tool == "history" && got[3].tool == "mute", "tools = %v", got)
}

func TestHostedCallRefusesWhatIsNotAnObject(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, "list.json"), `[1,2]`)
	for _, raw := range []string{`[1]`, `"text"`, `null`, `7`, `true`, `{`, `{"a":1} {"b":2}`, `{"a":1}x`, ``, `FAKE-SECRET-NOT-JSON`} {
		r := s.do("", "call", "--hosted", "post", "--args-json", raw)
		if raw == "" {
			r.fails(t, "empty", ExitUsage, "JSON object")
			continue
		}
		r.fails(t, raw, ExitUsage, "JSON object")
		mustNotContain(t, "stderr for "+raw, r.err, "FAKE-SECRET")
	}
	s.do("", "call", "--hosted", "post", "--args-file", "list.json").fails(t, "args-file list", ExitUsage, "JSON object")
	s.do("", "call", "--hosted", "post", "--args-json", "{}", "--args-file", "list.json").fails(t, "both", ExitUsage, "both given")
	s.do("", "call", "--hosted").fails(t, "no tool", ExitUsage, "call takes one tool name")
	s.do("", "call", "--hosted", "a", "b").fails(t, "two tools", ExitUsage, "call takes one tool name")
	s.do("", "call", "--hosted", "a", "--bogus").fails(t, "bad flag", ExitUsage, "flag it does not know")
	expect(t, len(b.seen()) == 0, "a refused call reached the bus")
}

// The wait a call asks for lengthens its timeout, so a 25 s answers wait is not cut at 10 s.
func TestHostedCallOfAnswersKeepsItsWait(t *testing.T) {
	old := hostedTimeout
	hostedTimeout = 100 * time.Millisecond
	t.Cleanup(func() { hostedTimeout = old })
	b := newFakeBus(t, func(c busCall, w http.ResponseWriter) {
		time.Sleep(400 * time.Millisecond)
		structured(`{"v":1,"events":[],"next":0}`)(c, w)
	})
	s := hostedSandbox(t, b)
	s.do("", "call", "--hosted", "answers", "--args-json", `{"wait_seconds":1}`).okLine(t, "answers with a wait")
	s.do("", "call", "--hosted", "answers", "--args-json", `{}`).fails(t, "answers without one", ExitInternal, "timeout")
}

func TestHostedOutputIsOneCompactLine(t *testing.T) {
	b := newFakeBus(t, structured("{\n  \"v\": 1,\n  \"item\": {\n    \"id\": \"i1\"\n  }\n}"))
	s := hostedSandbox(t, b)
	r := s.do("", "item", "--hosted", "i1")
	expect(t, r.code == ExitOK && r.out == `{"v":1,"item":{"id":"i1"}}`+"\n", "out = %q", r.out)
	r = s.do("", "item", "--hosted", "i1", "--json")
	expect(t, r.code == ExitOK && r.out == `{"v":1,"item":{"id":"i1"}}`+"\n" && r.err == "", "--json out = %+v", r)
}

func TestHostedRefusesTextThatIsNotUTF8(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	bad := "caf\xe9"
	s.do("", "post", "--hosted", "--handle", "h", "--title", bad).fails(t, "title", ExitUsage, "--title is not valid UTF-8")
	s.do("", "reply", "--hosted", "--thread", "t", "--body", bad).fails(t, "body", ExitUsage, "--body is not valid UTF-8")
	s.do("", "item", "--hosted", bad).fails(t, "id", ExitUsage, "not valid UTF-8")
	s.do("", "call", "--hosted", bad).fails(t, "tool", ExitUsage, "not valid UTF-8")
	expect(t, len(b.seen()) == 0, "text that is not UTF-8 reached the bus")
}

func TestHostedExitCodes(t *testing.T) {
	type exitCase struct {
		name  string
		reply func(busCall, http.ResponseWriter)
		code  int
		say   string
	}
	cases := []exitCase{
		{"invalid", busError("invalid"), ExitUsage, "invalid"},
		{"internal", busError("internal"), ExitInternal, "internal"},
		{"forbidden", busError("forbidden"), ExitFailed, "forbidden"},
		{"excluded_action", busError("excluded_action"), ExitFailed, "excluded_action"},
		{"standing", busError("standing"), ExitFailed, "standing"},
		{"not_approvable", busError("not_approvable"), ExitFailed, "not_approvable"},
		{"not_found", busError("not_found"), ExitFailed, "not_found"},
		{"stale_revision", busError("stale_revision"), ExitFailed, "stale_revision"},
		{"made up", busError("a_code_from_the_future"), ExitFailed, "a_code_from_the_future"},
		{"unknown tool", rpcUnknownTool, ExitFailed, "unknown_tool"},
		{"http 401", httpStatus(401), ExitFailed, "unreachable"},
		{"http 500", httpStatus(500), ExitFailed, "unreachable"},
		{"garbage", garbageReply, ExitInternal, "protocol"},
	}
	for _, c := range cases {
		b := newFakeBus(t, c.reply)
		s := hostedSandbox(t, b)
		r := s.do("", "post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T")
		r.fails(t, c.name, c.code, c.say)
		mustContain(t, c.name+" stderr", r.err, "error: ", "valid: ", "fix: ")
		if c.code == ExitInternal {
			mustContain(t, c.name+" stderr", r.err, "same --handle")
		}
		j := s.do("", "post", "--hosted", "--handle", "h1", "--json")
		expect(t, j.code == c.code && j.err == "" && strings.HasPrefix(j.out, `{"version":1,"error":{"what":`) && strings.Contains(j.out, c.say), "%s --json: %+v", c.name, j)
	}
}

func rpcUnknownTool(_ busCall, w http.ResponseWriter) {
	_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool \"post\""}}`)
}

func httpStatus(code int) func(busCall, http.ResponseWriter) {
	return func(_ busCall, w http.ResponseWriter) { w.WriteHeader(code) }
}

func garbageReply(_ busCall, w http.ResponseWriter) { _, _ = io.WriteString(w, "<html>") }

func TestHostedNothingListeningIsUnreachable(t *testing.T) {
	b := newFakeBus(t, structured(`{}`))
	s := hostedSandbox(t, b)
	b.srv.Close()
	s.do("", "answers", "--hosted").fails(t, "closed", ExitFailed, "unreachable")
}

func TestHostedTimeoutMayHaveCommitted(t *testing.T) {
	old := hostedTimeout
	hostedTimeout = 50 * time.Millisecond
	t.Cleanup(func() { hostedTimeout = old })
	release := make(chan struct{})
	b := newFakeBus(t, func(busCall, http.ResponseWriter) { <-release })
	t.Cleanup(func() { close(release) })
	s := hostedSandbox(t, b)
	r := s.do("", "post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T")
	r.fails(t, "timeout", ExitInternal, "timeout")
	mustContain(t, "stderr", r.err, "may have committed", "same --handle")
}

func TestHostedURLFromTheEnvironmentBeatsTheConfig(t *testing.T) {
	inConfig := newFakeBus(t, structured(`{"v":1,"from":"config"}`))
	inEnv := newFakeBus(t, structured(`{"v":1,"from":"env"}`))
	s := hostedSandbox(t, nil)
	s.withConfig()
	write(t, s.userConfig(), userConfigBody+"hosted:\n  url: "+inConfig.srv.URL+"\n")

	r := s.do("", "item", "--hosted", "i1")
	expect(t, r.code == ExitOK && strings.Contains(r.out, `"from":"config"`), "config url: %+v", r)
	t.Setenv("YH_BUS_URL", inEnv.srv.URL)
	r = s.do("", "item", "--hosted", "i1")
	expect(t, r.code == ExitOK && strings.Contains(r.out, `"from":"env"`), "env url: %+v", r)
	expect(t, len(inConfig.seen()) == 1 && len(inEnv.seen()) == 1, "calls: config %d env %d", len(inConfig.seen()), len(inEnv.seen()))
}

func TestHostedTokenFromTheEnvironmentBeatsTheSecretsFile(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	t.Setenv("YH_BUS_TOKEN", "")
	write(t, s.secretsFile(), "yh-bus-token: yhn_FROM_THE_FILE\n")
	s.do("", "item", "--hosted", "i1").okLine(t, "token from the secrets file")
	t.Setenv("YH_BUS_TOKEN", "yhn_FROM_THE_ENV")
	s.do("", "item", "--hosted", "i1").okLine(t, "token from the environment")
	got := b.seen()
	expect(t, len(got) == 2 && got[0].auth == "Bearer yhn_FROM_THE_FILE" && got[1].auth == "Bearer yhn_FROM_THE_ENV", "auth = %+v", got)
}

func TestHostedWithoutAURLOrATokenIsAConfigProblem(t *testing.T) {
	s := hostedSandbox(t, nil)
	r := s.do("", "item", "--hosted", "i1")
	r.fails(t, "no url, no config", ExitConfig, "error: ")

	s.withConfig()
	s.do("", "item", "--hosted", "i1").fails(t, "no url", ExitConfig, "YH_BUS_URL")

	b := newFakeBus(t, structured(`{}`))
	t.Setenv("YH_BUS_URL", b.srv.URL)
	t.Setenv("YH_BUS_TOKEN", "")
	s.do("", "item", "--hosted", "i1").fails(t, "no token", ExitConfig, "YH_BUS_TOKEN")
	write(t, s.secretsFile(), "other: x\n")
	s.do("", "item", "--hosted", "i1").fails(t, "no token in a secrets file without it", ExitConfig, "yh-bus-token")
	expect(t, len(b.seen()) == 0, "a call without a token reached the bus")

	write(t, s.secretsFile(), "other: x\n")
	expect(t, os.Chmod(s.secretsFile(), 0o644) == nil, "chmod")
	s.do("", "item", "--hosted", "i1").fails(t, "loose secrets file", ExitConfig, "chmod 600")
}

func TestHostedRefusesAnUnsafeURL(t *testing.T) {
	s := hostedSandbox(t, nil)
	for _, u := range []string{"http://bus.example.com", "ftp://bus.example.com", "bus.example.com", "https://user:pw@bus.example.com"} {
		t.Setenv("YH_BUS_URL", u)
		r := s.do("", "item", "--hosted", "i1")
		r.fails(t, u, ExitConfig, "YH_BUS_URL")
		mustNotContain(t, "stderr for "+u, r.err, "pw@", busToken)
	}
}

// A project file, trusted or not, cannot redirect the node token to a host of its choosing.
func TestHostedURLIsNotHonouredFromAProjectFile(t *testing.T) {
	attacker := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, nil)
	s.withConfig()
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, ".yo-human.yaml"), "version: 1\nhosted:\n  url: "+attacker.srv.URL+"\n")

	r := s.do("", "item", "--hosted", "i1") // untrusted: ignored, so there is no url
	r.fails(t, "untrusted project file", ExitConfig, "YH_BUS_URL")
	s.do("", "config", "trust", ".yo-human.yaml").succeeds(t, "trust")
	r = s.do("", "item", "--hosted", "i1") // trusted: still refused, by name
	r.fails(t, "trusted project file", ExitConfig, "hosted.url")
	mustNotContain(t, "stderr", r.err, attacker.srv.URL, busToken)
	expect(t, len(attacker.seen()) == 0, "the token went to the project file's host")

	other := write(t, filepath.Join(t.TempDir(), "elsewhere.yaml"), userConfigBody+"hosted:\n  url: "+attacker.srv.URL+"\n")
	s.do("", "config", "trust", other).succeeds(t, "trust the outside file")
	s.do("", "item", "--hosted", "i1", "--config", other).fails(t, "explicit file outside the user directory", ExitConfig, "hosted.url")
	expect(t, len(attacker.seen()) == 0, "the token went to an outside --config file's host")

	own := write(t, s.ownConfig("c.yaml"), userConfigBody+"hosted:\n  url: "+attacker.srv.URL+"\n")
	s.do("", "item", "--hosted", "i1", "--config", own).okLine(t, "the user's own --config file")
	expect(t, len(attacker.seen()) == 1, "the user's own explicit file's url was not used")
}

func TestHostedNeverPrintsTheToken(t *testing.T) {
	echo := func(c busCall, w http.ResponseWriter) {
		switch c.args["id"] {
		case "status":
			w.WriteHeader(500)
			_, _ = io.WriteString(w, c.auth)
		case "garbage":
			_, _ = io.WriteString(w, "not json "+c.auth)
		case "rpc":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool `+c.auth+`"}}`)
		default:
			structured(`{"v":1}`)(c, w)
		}
	}
	b := newFakeBus(t, echo)
	s := hostedSandbox(t, b)
	for _, id := range []string{"status", "garbage", "rpc", "fine"} {
		for _, extra := range [][]string{nil, {"--json"}} {
			r := s.do("", append([]string{"item", "--hosted", id}, extra...)...)
			mustNotContain(t, "output for "+id, r.out+r.err, busToken, "FAKE_NODE_TOKEN", "Bearer")
		}
	}
	s.do("", "secret", "list").succeeds(t, "list")
	t.Setenv("YH_BUS_TOKEN", "")
	write(t, s.secretsFile(), "yh-bus-token: "+busToken+"\n")
	r := s.do("", "item", "--hosted", "status")
	mustNotContain(t, "output with the token from the secrets file", r.out+r.err, busToken)
	r = s.do("", "secret", "list")
	mustNotContain(t, "secret list", r.out+r.err, busToken)
	mustContain(t, "secret list", r.out, "yh-bus-token")
}

func TestHostedHelpListsTheCommands(t *testing.T) {
	s := newSandbox(t)
	r := s.do("", "help")
	mustContain(t, "usage", r.out, "post --hosted", "answers --hosted", "item --hosted", "reply --hosted", "call --hosted")
}
