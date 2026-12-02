package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Exploded-views/yo-human/internal/channel"
)

const mcpWait = 10 * time.Second

// mcpClient drives `yo-human mcp` over raw pipes, one JSON-RPC line at a time.
type mcpClient struct {
	t      *testing.T
	w      *io.PipeWriter
	r      *io.PipeReader
	lines  chan string
	done   chan struct{} // closed when the run goroutine has returned
	code   int           // the run's exit code, valid once done is closed
	stderr bytes.Buffer  // the run's stderr, valid once done is closed
	once   sync.Once
	exit   int
	nextID int
}

// startMCP runs the mcp verb in a goroutine on pipes. Start it after the sandbox is built.
// When the run returns, its ends of both pipes are closed, so a client Write or Read fails at once.
func startMCP(t *testing.T) *mcpClient {
	t.Helper()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	c := &mcpClient{t: t, w: inW, r: inR, lines: make(chan string, 1024), done: make(chan struct{})}
	go func() {
		c.code = run([]string{"mcp"}, inR, outW, &c.stderr)
		_ = inR.CloseWithError(io.ErrClosedPipe)
		_ = outW.Close()
		close(c.done)
	}()
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 8<<20)
		for sc.Scan() {
			c.lines <- sc.Text()
		}
		close(c.lines)
	}()
	t.Cleanup(func() { c.stop() })
	return c
}

// stop sends EOF and returns the exit code of the run, once.
func (c *mcpClient) stop() int {
	c.once.Do(func() {
		_ = c.w.Close()
		select {
		case <-c.done:
			c.exit = c.code
		case <-time.After(mcpWait):
			c.t.Errorf("yo-human mcp did not exit after EOF")
			c.exit = -1
			_ = c.r.Close()
		}
	})
	return c.exit
}

// sendLine writes one line to the server.
func (c *mcpClient) sendLine(line string) {
	c.t.Helper()
	if _, err := c.w.Write([]byte(line + "\n")); err != nil {
		c.failExited("write to the server failed: " + err.Error())
	}
}

// failExited fails the test because the server went away, with its exit code and stderr.
func (c *mcpClient) failExited(why string) {
	c.t.Helper()
	select {
	case <-c.done:
		c.t.Fatalf("the server exited with code %d before replying (%s)\nstderr: %s",
			c.code, why, c.stderr.String())
	case <-time.After(mcpWait):
		c.t.Fatalf("no reply within %s (%s)", mcpWait, why)
	}
}

// readLine returns the next line the server wrote, failing fast when the server exits and after
// mcpWait when it stays silent.
func (c *mcpClient) readLine() string {
	c.t.Helper()
	select {
	case line, ok := <-c.lines:
		if !ok {
			c.failExited("stdout closed")
		}
		return line
	case <-c.done:
		select { // a reply written just before the exit is still read
		case line, ok := <-c.lines:
			if ok {
				return line
			}
		case <-time.After(time.Second):
		}
		c.failExited("the run returned")
	case <-time.After(mcpWait):
		c.t.Fatalf("no reply within %s", mcpWait)
	}
	return ""
}

// request sends one request and returns the decoded reply line. The raw line is kept in "_raw".
func (c *mcpClient) request(method string, params any) map[string]any {
	c.t.Helper()
	c.nextID++
	req := map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method}
	if params != nil {
		req["params"] = params
	}
	b, err := json.Marshal(req)
	if err != nil {
		c.t.Fatal(err)
	}
	c.sendLine(string(b))
	line := c.readLine()
	var m map[string]any
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		c.t.Fatalf("reply %q is not a JSON object: %v", line, err)
	}
	if m["jsonrpc"] != "2.0" || m["id"] != float64(c.nextID) {
		c.t.Fatalf("reply %q is not the JSON-RPC 2.0 answer to id %d", line, c.nextID)
	}
	m["_raw"] = line
	return m
}

// initialize performs the handshake and returns the initialize result.
func (c *mcpClient) initialize() map[string]any {
	c.t.Helper()
	m := c.request("initialize", map[string]any{
		"protocolVersion": "2025-11-25",
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "t", "version": "0"},
	})
	res, ok := m["result"].(map[string]any)
	if !ok {
		c.t.Fatalf("initialize failed: %v", m["_raw"])
	}
	c.sendLine(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	return res
}

// listRaw returns the tools/list reply line and the tools it lists.
func (c *mcpClient) listRaw() (string, []map[string]any) {
	c.t.Helper()
	m := c.request("tools/list", nil)
	res, ok := m["result"].(map[string]any)
	if !ok {
		c.t.Fatalf("tools/list failed: %v", m["_raw"])
	}
	var tools []map[string]any
	for _, v := range res["tools"].([]any) {
		tools = append(tools, v.(map[string]any))
	}
	return m["_raw"].(string), tools
}

// toolByName finds a listed tool.
func toolByName(t *testing.T, tools []map[string]any, name string) map[string]any {
	t.Helper()
	for _, tool := range tools {
		if tool["name"] == name {
			return tool
		}
	}
	t.Fatalf("no tool named %q among %v", name, tools)
	return nil
}

// mcpResult is one tools/call result.
type mcpResult struct {
	isError bool
	sc      map[string]any
	text    string
	raw     string
}

// exit is the "exit" member of the structured content, or -1.
func (r mcpResult) exit() int {
	if f, ok := r.sc["exit"].(float64); ok {
		return int(f)
	}
	return -1
}

// status is the "status" member of the structured content.
func (r mcpResult) status() string {
	s, _ := r.sc["status"].(string)
	return s
}

// call runs a tool; args is marshalled as the arguments member (a json.RawMessage goes out as is).
func (c *mcpClient) call(tool string, args any) mcpResult {
	c.t.Helper()
	m := c.request("tools/call", map[string]any{"name": tool, "arguments": args})
	res, ok := m["result"].(map[string]any)
	if !ok {
		c.t.Fatalf("tools/call %s answered with a JSON-RPC error: %v", tool, m["_raw"])
	}
	out := mcpResult{raw: m["_raw"].(string)}
	out.isError, _ = res["isError"].(bool)
	out.sc, _ = res["structuredContent"].(map[string]any)
	content, _ := res["content"].([]any)
	if len(content) == 1 {
		item, _ := content[0].(map[string]any)
		out.text, _ = item["text"].(string)
	}
	return out
}

// wantResult fails unless the result has the given exit code and isError value.
func wantResult(t *testing.T, label string, r mcpResult, exit int, isError bool) {
	t.Helper()
	if r.exit() != exit || r.isError != isError {
		t.Fatalf("%s: exit=%d isError=%v, want exit=%d isError=%v\n%s",
			label, r.exit(), r.isError, exit, isError, r.raw)
	}
}

// wantRefused fails unless the result is a refused call: isError, exit 64, error.what set.
func wantRefused(t *testing.T, label string, r mcpResult) {
	t.Helper()
	wantResult(t, label, r, ExitUsage, true)
	e, _ := r.sc["error"].(map[string]any)
	if what, _ := e["what"].(string); what == "" {
		t.Fatalf("%s: no error.what in %s", label, r.raw)
	}
}

// keysOf returns the sorted top-level keys of a JSON object.
func keysOf(m map[string]any) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

// The verb serves on stdin and stdout until EOF, then exits 0; serverInfo and instructions are set.
func TestMCPServesUntilEOF(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	res := c.initialize()
	info, _ := res["serverInfo"].(map[string]any)
	if info["name"] != "yo-human" {
		t.Fatalf("serverInfo = %v, want name yo-human", info)
	}
	if ins, _ := res["instructions"].(string); !strings.Contains(ins, "levels") {
		t.Fatalf("instructions = %q, want a non-empty text that mentions levels", ins)
	}
	if code := c.stop(); code != ExitOK {
		t.Fatalf("exit code %d after EOF, want 0", code)
	}
}

// The verb takes no arguments.
func TestMCPTakesNoArguments(t *testing.T) {
	s, _ := notifySandbox(t)
	s.do("", "mcp", "extra").fails(t, "mcp extra", ExitUsage, "mcp takes no arguments")
}

// The usage lists the mcp command, and mcp answers --help.
func TestMCPIsInTheUsageAndHelp(t *testing.T) {
	s, _ := notifySandbox(t)
	r := s.do("", "help")
	expect(t, r.code == ExitOK && strings.Contains(r.out, "\n  mcp "), "help: %+v; want a line for mcp", r)
	r = s.do("", "mcp", "--help")
	expect(t, r.code == ExitOK && strings.Contains(r.out, "mcp"), "mcp --help: %+v; want exit 0 and the usage", r)
}

// The tools are exactly notify, levels, resolve and status, in that order.
func TestMCPListsFourToolsInOrder(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	_, tools := c.listRaw()
	var names []string
	for _, tool := range tools {
		names = append(names, tool["name"].(string))
	}
	want := []string{"notify", "levels", "resolve", "status"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
}

// Each tool carries the four annotation hints with its values.
func TestMCPToolAnnotations(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	_, tools := c.listRaw()
	cases := map[string][4]bool{ // readOnly, destructive, idempotent, openWorld
		"notify":  {false, false, false, true},
		"levels":  {false, false, false, true},
		"status":  {false, false, false, true},
		"resolve": {false, false, true, true},
	}
	for name, want := range cases {
		a, _ := toolByName(t, tools, name)["annotations"].(map[string]any)
		got := [4]any{a["readOnlyHint"], a["destructiveHint"], a["idempotentHint"], a["openWorldHint"]}
		if len(a) != 4 || got != [4]any{want[0], want[1], want[2], want[3]} {
			t.Errorf("%s annotations = %v, want readOnly,destructive,idempotent,openWorld = %v", name, a, want)
		}
	}
}

// Each input schema is an object that refuses unknown fields, with the documented properties.
func TestMCPInputSchemas(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	_, tools := c.listRaw()
	cases := []struct {
		tool     string
		props    map[string]string // name -> JSON type
		required []string
	}{
		{"notify", map[string]string{"level": "string", "title": "string", "body": "string", "ask": "string",
			"link": "string", "dedup_key": "string", "project": "string", "agent": "string",
			"confirm": "string"}, []string{"level", "title"}},
		{"resolve", map[string]string{"dedup_key": "string", "note": "string", "project": "string"},
			[]string{"dedup_key"}},
		{"status", map[string]string{"project": "string", "all": "boolean"}, nil},
		{"levels", map[string]string{}, nil},
	}
	for _, tc := range cases {
		schema, _ := toolByName(t, tools, tc.tool)["inputSchema"].(map[string]any)
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Errorf("%s schema = %v, want type object and additionalProperties false", tc.tool, schema)
		}
		props, _ := schema["properties"].(map[string]any)
		got := map[string]string{}
		for name, p := range props {
			pm, _ := p.(map[string]any)
			got[name], _ = pm["type"].(string)
		}
		if !reflect.DeepEqual(got, tc.props) {
			t.Errorf("%s properties = %v, want %v", tc.tool, got, tc.props)
		}
		var req []string
		for _, r := range asAnySlice(schema["required"]) {
			req = append(req, r.(string))
		}
		sort.Strings(req)
		if !reflect.DeepEqual(req, tc.required) {
			t.Errorf("%s required = %v, want %v", tc.tool, req, tc.required)
		}
	}
}

// asAnySlice is v as a JSON array, or nil.
func asAnySlice(v any) []any {
	l, _ := v.([]any)
	return l
}

// notifyDescription is the description of the notify tool in a fresh tools/list.
func notifyDescription(t *testing.T, c *mcpClient) string {
	t.Helper()
	_, tools := c.listRaw()
	d, _ := toolByName(t, tools, "notify")["description"].(string)
	return d
}

// descLine is the line of a description that starts with name and a space.
func descLine(t *testing.T, desc, name string) string {
	t.Helper()
	for _, l := range strings.Split(desc, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), name+" (") {
			return strings.TrimSpace(l)
		}
	}
	t.Fatalf("description has no line for level %q:\n%s", name, desc)
	return ""
}

// The notify description has one line per level with its ask, quiet-hours rule and use_when.
func TestMCPNotifyDescriptionListsEveryLevel(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	desc := notifyDescription(t, c)
	want := map[string]string{
		"note":  "note (ask optional, quiet hours send): FYI only",
		"night": "night (ask required, quiet hours hold): can wait until morning",
		"page":  "page (ask required, quiet hours send): production is down",
	}
	for name, prefix := range want {
		line := descLine(t, desc, name)
		if !strings.HasPrefix(line, prefix) {
			t.Errorf("line for %s = %q, want it to start with %q", name, line, prefix)
		}
	}
}

// Only a level whose sends include critical or time-sensitive is marked as able to wake the human.
func TestMCPNotifyDescriptionMarksTheWakeUpLevel(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	desc := notifyDescription(t, c)
	const marker = "can wake the human"
	if !strings.Contains(descLine(t, desc, "page"), marker) {
		t.Errorf("page line lacks %q:\n%s", marker, desc)
	}
	for _, quiet := range []string{"note", "night"} {
		if strings.Contains(descLine(t, desc, quiet), marker) {
			t.Errorf("%s line has %q though it cannot wake anyone:\n%s", quiet, marker, desc)
		}
	}
}

// A confirm level shows needs confirm; the others do not.
func TestMCPNotifyDescriptionShowsConfirm(t *testing.T) {
	confirmSandbox(t)
	c := startMCP(t)
	c.initialize()
	desc := notifyDescription(t, c)
	if !strings.Contains(descLine(t, desc, "page"), "needs confirm") {
		t.Errorf("page line lacks needs confirm:\n%s", desc)
	}
	for _, other := range []string{"note", "night"} {
		if strings.Contains(descLine(t, desc, other), "needs confirm") {
			t.Errorf("%s line says needs confirm:\n%s", other, desc)
		}
	}
}

// An edit to the config between two lists shows in the second.
func TestMCPDescriptionFollowsTheConfig(t *testing.T) {
	s, _ := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	if desc := notifyDescription(t, c); !strings.Contains(desc, "FYI only") {
		t.Fatalf("first description lacks the first use_when:\n%s", desc)
	}
	edited := strings.Replace(notifyConfigBody, `use_when: "FYI only"`, `use_when: "edited between lists"`, 1)
	write(t, s.userConfig(), edited)
	desc := notifyDescription(t, c)
	if !strings.Contains(desc, "edited between lists") || strings.Contains(desc, "FYI only") {
		t.Fatalf("second description does not show the edit:\n%s", desc)
	}
}

// No secret value and no secret name appears in tools/list, levels or status output.
func TestMCPLeaksNoSecretValueOrName(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	raw, _ := c.listRaw()
	outputs := []string{raw, c.call("levels", map[string]any{}).raw, c.call("status", map[string]any{}).raw}
	for i, out := range outputs {
		mustNotContain(t, "output "+string(rune('0'+i)), out, "FAKE-", "pd-critical", "ntfy-topic")
	}
}

// With an unreadable config, tools/list still works and says so; levels then fails with exit 78.
func TestMCPUnreadableConfig(t *testing.T) {
	s, _ := notifySandbox(t)
	write(t, s.userConfig(), "version: [")
	c := startMCP(t)
	c.initialize()
	desc := notifyDescription(t, c)
	mustContain(t, "notify description", desc, "could not be read", "levels")
	r := c.call("levels", map[string]any{})
	wantResult(t, "levels with a broken config", r, ExitConfig, true)
}

// A delivered notify: status delivered, exit 0, the text equals the structured object, the fake got it.
func TestMCPNotifyDelivered(t *testing.T) {
	_, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	r := c.call("notify", map[string]any{"level": "note", "title": "build done", "dedup_key": "d1"})
	wantResult(t, "notify note", r, ExitOK, false)
	if r.status() != "delivered" {
		t.Fatalf("status = %q, want delivered\n%s", r.status(), r.raw)
	}
	if len(fk["phone"].Sent) != 1 || fk["phone"].Sent[0].Title != "build done" {
		t.Fatalf("phone got %+v, want one send titled build done", fk["phone"].Sent)
	}
	var fromText map[string]any
	if err := json.Unmarshal([]byte(r.text), &fromText); err != nil || !reflect.DeepEqual(fromText, r.sc) {
		t.Fatalf("content text %q (%v) does not equal structuredContent %v", r.text, err, r.sc)
	}
	if r.sc["version"] == nil {
		t.Fatalf("structuredContent lacks the CLI's version member: %v", r.sc)
	}
}

// A queued notify (the channels are down): exit 75, not an error, status queued, with a next step.
func TestMCPNotifyQueuedIsNotAnError(t *testing.T) {
	s, fk := notifySandbox(t)
	failing(fk["phone"], channel.Transient)
	failing(fk["pager"], channel.Transient)
	c := startMCP(t)
	c.initialize()
	r := c.call("notify", map[string]any{"level": "page", "title": "disk full", "ask": "free space?", "dedup_key": "q1"})
	wantResult(t, "queued notify", r, ExitQueued, false)
	if r.status() != "queued" {
		t.Fatalf("status = %q, want queued\n%s", r.status(), r.raw)
	}
	if next, _ := r.sc["next"].(string); next == "" {
		t.Fatalf("no next step in %s", r.raw)
	}
	expect(t, s.entries("queue") > 0, "nothing was queued")
}

// Parity: notify through MCP and `notify --json` with the same flags give the same keys and status.
func TestMCPNotifyMatchesTheCLI(t *testing.T) {
	s, _ := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	viaMCP := c.call("notify", map[string]any{
		"level": "note", "title": "same", "body": "b", "link": "https://example.com/x",
		"project": "p", "agent": "a", "dedup_key": "mcp-key",
	})
	cli := s.do("", "notify", "--json", "--level", "note", "--title", "same", "--body", "b",
		"--link", "https://example.com/x", "--project", "p", "--agent", "a", "--dedup-key", "cli-key")
	var viaCLI map[string]any
	if err := json.Unmarshal([]byte(cli.out), &viaCLI); err != nil || cli.code != ExitOK {
		t.Fatalf("notify --json: %+v (%v)", cli, err)
	}
	delete(viaMCP.sc, "exit")
	if !reflect.DeepEqual(keysOf(viaMCP.sc), keysOf(viaCLI)) || viaMCP.status() != viaCLI["status"] {
		t.Fatalf("MCP keys %v status %q; CLI keys %v status %v", keysOf(viaMCP.sc), viaMCP.status(),
			keysOf(viaCLI), viaCLI["status"])
	}
}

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

// resolve of an open key: exit 0, status resolved.
func TestMCPResolve(t *testing.T) {
	_, _ = notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	wantResult(t, "open the incident", c.call("notify", map[string]any{
		"level": "page", "title": "disk", "ask": "free space?", "dedup_key": "r1"}), ExitOK, false)
	r := c.call("resolve", map[string]any{"dedup_key": "r1"})
	wantResult(t, "resolve", r, ExitOK, false)
	if r.status() != "resolved" {
		t.Fatalf("status = %q, want resolved\n%s", r.status(), r.raw)
	}
}

// status takes project and all; levels lists every configured level.
func TestMCPStatusAndLevels(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	wantResult(t, "status", c.call("status", map[string]any{}), ExitOK, false)
	wantResult(t, "status with args", c.call("status", map[string]any{"project": "p", "all": true}), ExitOK, false)
	r := c.call("levels", map[string]any{})
	wantResult(t, "levels", r, ExitOK, false)
	levels := asAnySlice(r.sc["levels"])
	var names []string
	for _, l := range levels {
		names = append(names, l.(map[string]any)["name"].(string))
	}
	sort.Strings(names)
	if !reflect.DeepEqual(names, []string{"night", "note", "page"}) {
		t.Fatalf("levels = %v, want night, note, page\n%s", names, r.raw)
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
	sentNothing(t, s, fk, "bad arguments")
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

// body and ask keep newlines and quotes exactly as given.
func TestMCPKeepsNewlinesAndQuotes(t *testing.T) {
	_, fk := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	body := "line one\nline \"two\"\n\ttabbed, 'single' and \\ backslash\n"
	ask := "Restart \"db\"?\nYes or no."
	r := c.call("notify", map[string]any{"level": "note", "title": "t", "body": body, "ask": ask})
	wantResult(t, "multi-line notify", r, ExitOK, false)
	sent := fk["phone"].Sent
	if len(sent) != 1 || sent[0].Body != body || sent[0].Ask != ask {
		t.Fatalf("phone got %+v, want the body %q and ask %q unchanged", sent, body, ask)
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

// The official go-sdk client can connect, list the four tools and call one.
func TestMCPWorksWithTheSDKClient(t *testing.T) {
	notifySandbox(t)
	cs, ctx, done := connectSDK(t)
	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 4 {
		t.Fatalf("ListTools = %v (%v), want 4 tools", tools, err)
	}
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "levels"})
	if err != nil || res.IsError {
		t.Fatalf("CallTool levels = %+v (%v), want a result without isError", res, err)
	}
	sc, _ := res.StructuredContent.(map[string]any)
	if sc["exit"] != float64(0) {
		t.Fatalf("structuredContent = %v, want exit 0", sc)
	}
	if err := cs.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	wantServerExit(t, done)
}

// connectSDK runs the mcp verb on in-memory pipes and connects the official client to it. The
// returned channel yields the run's exit code. Every call on the session shares one deadline.
func connectSDK(t *testing.T) (*mcp.ClientSession, context.Context, <-chan int) {
	t.Helper()
	srvIn, cliOut := io.Pipe()
	cliIn, srvOut := io.Pipe()
	done := make(chan int, 1)
	go func() {
		var errb bytes.Buffer
		code := run([]string{"mcp"}, srvIn, srvOut, &errb)
		_ = srvIn.CloseWithError(io.ErrClosedPipe)
		_ = srvOut.Close()
		done <- code
	}()
	ctx, cancel := context.WithTimeout(context.Background(), mcpWait)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.IOTransport{Reader: cliIn, Writer: cliOut}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return cs, ctx, done
}

// wantServerExit fails unless the run returned 0 within mcpWait.
func wantServerExit(t *testing.T, done <-chan int) {
	t.Helper()
	select {
	case code := <-done:
		if code != ExitOK {
			t.Fatalf("exit code %d after the client closed, want 0", code)
		}
	case <-time.After(mcpWait):
		t.Fatal("yo-human mcp did not exit after the client closed")
	}
}
