package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/channel"
)

// A missing title is refused with exit 64 and error.what, and nothing is sent.
func TestMCPNotifyMissingTitleIsRefused(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	wantRefused(t, "missing title", c.call("notify", map[string]any{"level": "note"}))
	sentNothing(t, s, fk, "missing title")
}

// A confirm level without confirm is refused; with confirm equal to the level, it sends.
func TestMCPNotifyConfirmGuard(t *testing.T) {
	s, fk := confirmSandbox(t)
	c := startMCP(t)
	c.initialize()
	args := map[string]any{"level": "page", "title": "db down", "ask": "restart it?"}
	wantRefused(t, "page without confirm", c.call("notify", args))
	sentNothing(t, s, fk, "page without confirm")
	args["confirm"] = "page"
	r := c.call("notify", args)
	wantResult(t, "page with confirm", r, ExitOK, false)
	if len(fk["pager"].Sent) != 1 {
		t.Fatalf("pager got %d sends, want 1", len(fk["pager"].Sent))
	}
}

// A title that looks like a flag stays the title.
func TestMCPTitleLikeAFlagStaysATitle(t *testing.T) {
	_, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	r := c.call("notify", map[string]any{"level": "note", "title": "--level=page"})
	wantResult(t, "flag-like title", r, ExitOK, false)
	sent := fk["phone"].Sent
	if len(sent) != 1 || sent[0].Title != "--level=page" || sent[0].Level != "note" {
		t.Fatalf("phone got %+v, want one note-level send titled --level=page", sent)
	}
}

// A body of exactly "-" is refused (it would read stdin), and nothing is sent.
func TestMCPBodyDashIsRefused(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	wantRefused(t, "body -", c.call("notify", map[string]any{"level": "note", "title": "t", "body": "-"}))
	sentNothing(t, s, fk, "body -")
}

// Unknown fields and wrong types are refused with exit 64, and nothing is sent.
func TestMCPBadArgumentsAreRefused(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	wantRefused(t, "unknown field", c.call("notify", json.RawMessage(
		`{"level":"note","title":"t","bogus":1}`)))
	wantRefused(t, "title is a number", c.call("notify", json.RawMessage(
		`{"level":"note","title":5}`)))
	wantRefused(t, "all is a string", c.call("status", json.RawMessage(`{"all":"yes"}`)))
	wantRefused(t, "levels takes no fields", c.call("levels", json.RawMessage(`{"x":1}`)))
	wantRefused(t, "dedup_key is a number", c.call("resolve", json.RawMessage(`{"dedup_key":5}`)))
	sentNothing(t, s, fk, "bad arguments")
}

// A tools/call without an arguments member, or with null, runs the tool as if it got {}.
func TestMCPAbsentArgumentsMeanNone(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	for name, params := range map[string]map[string]any{
		"absent": {"name": "levels"},
		"null":   {"name": "levels", "arguments": nil},
	} {
		m := c.request("tools/call", params)
		res, _ := m["result"].(map[string]any)
		sc, _ := res["structuredContent"].(map[string]any)
		if res["isError"] != false || sc["exit"] != float64(0) {
			t.Fatalf("levels with %s arguments: %v, want exit 0 and no error", name, m["_raw"])
		}
	}
}

// An empty value is passed to the CLI, not dropped: an empty link is refused the same way.
func TestMCPAnEmptyValueIsPassedThrough(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	viaMCP := c.call("notify", map[string]any{"level": "note", "title": "t", "link": ""})
	viaCLI := s.do("", "notify", "--json", "--level", "note", "--title", "t", "--link=")
	if viaCLI.code != ExitUsage {
		t.Fatalf("the CLI with --link= exited %d, want 64: %+v", viaCLI.code, viaCLI)
	}
	wantRefused(t, "empty link via MCP", viaMCP)
	sentNothing(t, s, fk, "empty link")
}

// Only the four tools exist: a tools/call naming page is a JSON-RPC -32602 and sends nothing.
func TestMCPUnknownToolIsAProtocolError(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	m := c.request("tools/call", map[string]any{"name": "page", "arguments": map[string]any{}})
	e, _ := m["error"].(map[string]any)
	if e["code"] != float64(-32602) {
		t.Fatalf("tools/call page = %v, want JSON-RPC error -32602", m["_raw"])
	}
	sentNothing(t, s, fk, "unknown tool")
}

// Tool.Call stays a valid entry point: it gives the same exit as the by-name path the server uses.
func TestMCPToolCallMatchesTheByNamePath(t *testing.T) {
	notifySandbox(t)
	args := map[string]string{
		"notify":  `{"level":"note","title":"t"}`,
		"levels":  `{}`,
		"resolve": `{"dedup_key":"unopened"}`,
		"status":  `{}`,
	}
	for _, tool := range mcpTools() {
		raw := json.RawMessage(args[tool.Name])
		direct := tool.Call(context.Background(), raw)
		byName, found := mcpCall(context.Background(), tool.Name, raw)
		if !found || direct.IsError || byName.IsError || direct.Structured["exit"] != byName.Structured["exit"] {
			t.Fatalf("%s: Call = %+v, mcpCall = %+v (found %v); want the same, without an error",
				tool.Name, direct, byName, found)
		}
	}
}

// mcpFailingReader fails every read with an error that is not EOF.
type mcpFailingReader struct{}

func (mcpFailingReader) Read([]byte) (int, error) { return 0, errors.New("stdin broke") }

// A read error on stdin ends the server with exit 70 and an error on stderr, never stdout.
func TestMCPServeErrorExits70(t *testing.T) {
	notifySandbox(t)
	var out, errb bytes.Buffer
	code := run([]string{"mcp"}, mcpFailingReader{}, &out, &errb)
	expect(t, code == ExitInternal && out.Len() == 0 && strings.HasPrefix(errb.String(), "error: "),
		"run mcp: code=%d stdout=%q stderr=%q; want exit 70, empty stdout and an error: line",
		code, out.String(), errb.String())
}

// Output that is not a JSON object, or an empty one, becomes an internal error result.
func TestMCPResultOfNonJSONIsInternal(t *testing.T) {
	for _, out := range []string{"not json", "{}"} {
		r := resultOf([]byte(out), 0)
		e, _ := r.Structured["error"].(map[string]any)
		if what, _ := e["what"].(string); !r.IsError || r.Structured["exit"] != ExitInternal || what == "" {
			t.Fatalf("resultOf(%q) = %+v, want isError, exit 70 and an error.what", out, r)
		}
	}
}

// Arguments that are not an object are refused with exit 64.
func TestMCPNonObjectArgumentsAreRefused(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	for _, args := range []string{`"text"`, `[1,2]`, `5`, `true`} {
		wantRefused(t, "arguments "+args, c.call("notify", json.RawMessage(args)))
	}
	sentNothing(t, s, fk, "non-object arguments")
}

// body and ask reach the channels as the CLI would send them (it flattens ask to one line and
// trims the body), and the body's quotes, backslash and inner newline survive.
func TestMCPKeepsNewlinesAndQuotes(t *testing.T) {
	s, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	body := "line one\nline \"two\"\n\ttabbed, 'single' and \\ backslash\n"
	ask := "Restart \"db\"?\nYes or no."
	r := c.call("notify", map[string]any{"level": "note", "title": "t", "body": body, "ask": ask,
		"dedup_key": "k-mcp"})
	wantResult(t, "multi-line notify via MCP", r, ExitOK, false)
	cli := s.do("", "notify", "--level", "note", "--title", "t", "--body="+body, "--ask="+ask,
		"--dedup-key=k-cli")
	expect(t, cli.code == ExitOK, "notify via the CLI: %+v; want exit 0", cli)
	sent := fk["phone"].Sent
	if len(sent) != 2 {
		t.Fatalf("phone got %d sends, want 2 (one via MCP, one via the CLI)", len(sent))
	}
	if sent[0].Body != sent[1].Body || sent[0].Ask != sent[1].Ask {
		t.Fatalf("MCP sent body %q ask %q; the CLI sent body %q ask %q; want them identical",
			sent[0].Body, sent[0].Ask, sent[1].Body, sent[1].Ask)
	}
	for _, want := range []string{`line "two"`, `'single' and \ backslash`, "line one\nline"} {
		if !strings.Contains(sent[0].Body, want) {
			t.Fatalf("body %q lost %q", sent[0].Body, want)
		}
	}
}

// The server's stdout carries only JSON-RPC lines, and the CLI run's own output never reaches
// the process's stdout; warnings ride in structuredContent.warnings.
func TestMCPStdoutStaysClean(t *testing.T) {
	s, fk := withoutPagerSecret(t)
	failing(fk["phone"], channel.Transient)
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	realStdout := os.Stdout
	os.Stdout = pw
	restore := func() { os.Stdout = realStdout }
	defer restore()

	c := startMCP(t)
	c.initialize()
	c.listRaw()
	r := c.call("notify", map[string]any{"level": "page", "title": "t", "ask": "a", "dedup_key": "w1"})
	wantResult(t, "notify with a warning", r, ExitQueued, false)
	if len(asAnySlice(r.sc["warnings"])) == 0 {
		t.Fatalf("no warnings in structuredContent, want the pager's missing secret: %s", r.raw)
	}
	c.sendLine(`{"jsonrpc":"2.0","id":99,"method":"ping"}`)
	c.readLine()
	if code := c.stop(); code != ExitOK {
		t.Fatalf("exit code %d, want 0", code)
	}
	restore()
	_ = pw.Close()
	leaked, _ := io.ReadAll(pr)
	if len(leaked) != 0 {
		t.Fatalf("the run wrote %q to the process's stdout", leaked)
	}
	for line := range c.lines { // anything the server wrote after the last reply
		t.Errorf("unexpected extra line on stdout: %q", line)
	}
	_ = s
}
