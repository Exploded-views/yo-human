package mcpstdio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

const wait = 5 * time.Second

// wantRPCError is the error member of a JSON-RPC reply, as the tests decode it.
type wantRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// reply is one decoded output line.
type reply struct {
	Raw     string
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  map[string]any  `json:"result"`
	Error   *wantRPCError   `json:"error"`
}

// session drives Serve over a pair of io.Pipes.
type session struct {
	t      *testing.T
	q      chan []byte
	qOnce  sync.Once
	wdone  chan struct{}
	inR    *io.PipeReader
	inW    *io.PipeWriter
	lines  chan string
	result chan error
	cancel context.CancelFunc
}

// start runs Serve on s and returns a session to feed and read it.
func start(t *testing.T, s Server) *session {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	x := &session{
		t:      t,
		q:      make(chan []byte, 64),
		wdone:  make(chan struct{}),
		inR:    inR,
		inW:    inW,
		lines:  make(chan string, 1024),
		result: make(chan error, 1),
		cancel: cancel,
	}
	go func() {
		err := Serve(ctx, inR, outW, s)
		_ = outW.Close()
		x.result <- err
	}()
	go func() {
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 64*1024), 8<<20)
		for sc.Scan() {
			x.lines <- sc.Text()
		}
		close(x.lines)
	}()
	go func() {
		defer close(x.wdone)
		for b := range x.q {
			if _, err := inW.Write(b); err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = inR.Close()
		x.qOnce.Do(func() { close(x.q) })
		_ = inW.Close()
	})
	return x
}

// send queues one request line without blocking the test.
func (x *session) send(line string) {
	x.t.Helper()
	x.q <- []byte(line + "\n")
}

// parse decodes one output line and checks it is a JSON-RPC 2.0 object.
func parse(t *testing.T, line string) reply {
	t.Helper()
	var obj map[string]any
	if err := json.Unmarshal([]byte(line), &obj); err != nil {
		t.Fatalf("output line is not one JSON object: %q: %v", line, err)
	}
	if obj["jsonrpc"] != "2.0" {
		t.Fatalf("output line lacks jsonrpc 2.0: %q", line)
	}
	var r reply
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatalf("decode reply %q: %v", line, err)
	}
	r.Raw = line
	return r
}

// recvWithin returns the next reply, or false when none arrives in d.
func (x *session) recvWithin(d time.Duration) (reply, bool) {
	x.t.Helper()
	select {
	case line, ok := <-x.lines:
		if !ok {
			x.t.Fatalf("server closed its output while a reply was expected")
		}
		return parse(x.t, line), true
	case <-time.After(d):
		return reply{}, false
	}
}

// recv returns the next reply or fails the test after a timeout.
func (x *session) recv() reply {
	x.t.Helper()
	r, ok := x.recvWithin(wait)
	if !ok {
		x.t.Fatalf("no reply within %s", wait)
	}
	return r
}

// finish sends EOF and returns what Serve returned.
func (x *session) finish() error {
	x.t.Helper()
	x.qOnce.Do(func() { close(x.q) })
	select {
	case <-x.wdone:
	case <-time.After(wait):
		x.t.Fatalf("input writer did not finish")
	}
	_ = x.inW.Close()
	select {
	case err := <-x.result:
		return err
	case <-time.After(wait):
		x.t.Fatalf("Serve did not return after EOF")
	}
	return nil
}

// rpc builds one request line; a nil params is left out.
func rpc(t *testing.T, id any, method string, params any) string {
	t.Helper()
	m := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != nil {
		m["id"] = id
	}
	if params != nil {
		m["params"] = params
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	return string(b)
}

// asMap asserts v is a JSON object.
func asMap(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s is %T, want an object", what, v)
	}
	return m
}

// asList asserts v is a JSON array.
func asList(t *testing.T, v any, what string) []any {
	t.Helper()
	l, ok := v.([]any)
	if !ok {
		t.Fatalf("%s is %T, want an array", what, v)
	}
	return l
}

// wantErr asserts r is an error reply with the given code and raw id.
func wantErr(t *testing.T, r reply, code int, id string) {
	t.Helper()
	if r.Error == nil {
		t.Fatalf("want error %d, got %s", code, r.Raw)
	}
	if r.Error.Code != code {
		t.Fatalf("error code = %d, want %d: %s", r.Error.Code, code, r.Raw)
	}
	if string(r.ID) != id {
		t.Fatalf("id = %s, want %s: %s", r.ID, id, r.Raw)
	}
	if r.Result != nil {
		t.Fatalf("error reply carries a result: %s", r.Raw)
	}
}

// wantPing asserts r answers a ping with the given raw id.
func wantPing(t *testing.T, r reply, id string) {
	t.Helper()
	if r.Error != nil || r.Result == nil || len(r.Result) != 0 {
		t.Fatalf("want an empty result, got %s", r.Raw)
	}
	if string(r.ID) != id {
		t.Fatalf("id = %s, want %s", r.ID, id)
	}
}

// baseServer is a server with identity, instructions and no tools.
func baseServer() Server {
	return Server{
		Name:         "testsrv",
		Version:      "9.9.9",
		Instructions: "Read the levels first.",
		Tools:        func() []Tool { return nil },
	}
}

// initialize sends an initialize request with the given params and reads the reply.
func initialize(t *testing.T, x *session, params any) reply {
	t.Helper()
	x.send(rpc(t, 1, "initialize", params))
	return x.recv()
}

// initParams builds initialize params for a protocol version.
func initParams(version string) map[string]any {
	return map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "c", "version": "1"},
	}
}

// Every supported protocol version is echoed back.
func TestInitializeEchoesSupportedVersion(t *testing.T) {
	for _, v := range SupportedVersions {
		t.Run(v, func(t *testing.T) {
			x := start(t, baseServer())
			r := initialize(t, x, initParams(v))
			if r.Error != nil {
				t.Fatalf("initialize failed: %s", r.Raw)
			}
			if got := r.Result["protocolVersion"]; got != v {
				t.Fatalf("protocolVersion = %v, want %s", got, v)
			}
		})
	}
}

// An unsupported or missing version gets the newest supported one.
func TestInitializeFallsBackToLatest(t *testing.T) {
	cases := map[string]any{
		"unsupported": initParams("1999-01-01"),
		"missing": map[string]any{
			"capabilities": map[string]any{},
			"clientInfo":   map[string]any{"name": "c", "version": "1"},
		},
		"not a string": map[string]any{"protocolVersion": 5},
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			x := start(t, baseServer())
			r := initialize(t, x, params)
			if r.Error != nil {
				t.Fatalf("initialize failed: %s", r.Raw)
			}
			if got := r.Result["protocolVersion"]; got != SupportedVersions[0] {
				t.Fatalf("protocolVersion = %v, want %s", got, SupportedVersions[0])
			}
		})
	}
}

// The initialize result carries capabilities, serverInfo and instructions.
func TestInitializeResultShape(t *testing.T) {
	x := start(t, baseServer())
	r := initialize(t, x, initParams(SupportedVersions[0]))
	caps := asMap(t, r.Result["capabilities"], "capabilities")
	asMap(t, caps["tools"], "capabilities.tools")
	asMap(t, caps["resources"], "capabilities.resources")
	info := asMap(t, r.Result["serverInfo"], "serverInfo")
	if info["name"] != "testsrv" || info["version"] != "9.9.9" {
		t.Fatalf("serverInfo = %v", info)
	}
	if r.Result["instructions"] != "Read the levels first." {
		t.Fatalf("instructions = %v", r.Result["instructions"])
	}
}

// A notification (no id) gets no reply: the first line out answers the ping after it.
func TestNotificationsGetNoReply(t *testing.T) {
	for _, method := range []string{"notifications/initialized", "notifications/cancelled"} {
		t.Run(method, func(t *testing.T) {
			x := start(t, baseServer())
			x.send(rpc(t, nil, method, nil))
			x.send(rpc(t, 2, "ping", nil))
			wantPing(t, x.recv(), "2")
		})
	}
}

// ping answers an empty result and echoes a number id exactly.
func TestPingEchoesNumberID(t *testing.T) {
	x := start(t, baseServer())
	x.send(`{"jsonrpc":"2.0","id":7,"method":"ping"}`)
	r := x.recv()
	wantPing(t, r, "7")
	if r.JSONRPC != "2.0" {
		t.Fatalf("jsonrpc = %q", r.JSONRPC)
	}
}

// ping echoes a string id exactly, escapes and all.
func TestPingEchoesStringID(t *testing.T) {
	x := start(t, baseServer())
	x.send(`{"jsonrpc":"2.0","id":"abc-1","method":"ping"}`)
	wantPing(t, x.recv(), `"abc-1"`)
	x.send(`{"jsonrpc":"2.0","id":"a\"b","method":"ping"}`)
	wantPing(t, x.recv(), `"a\"b"`)
}

// A string id with <, > and & is echoed unescaped in the raw reply line.
func TestPingIDNotHTMLEscaped(t *testing.T) {
	x := start(t, baseServer())
	x.send(`{"jsonrpc":"2.0","id":"a<b>&c","method":"ping"}`)
	r := x.recv()
	wantPing(t, r, `"a<b>&c"`)
	if !strings.Contains(r.Raw, `"id":"a<b>&c"`) {
		t.Fatalf("id was escaped in the raw line: %s", r.Raw)
	}
}

// A message with "id": null is a notification: it gets no reply.
func TestNullIDGetsNoReply(t *testing.T) {
	x := start(t, baseServer())
	x.send(`{"jsonrpc":"2.0","id":null,"method":"ping"}`)
	x.send(rpc(t, 2, "ping", nil))
	wantPing(t, x.recv(), "2")
}

// An unknown method is error -32601 and keeps the request id.
func TestUnknownMethod(t *testing.T) {
	x := start(t, baseServer())
	x.send(rpc(t, 3, "no/such/method", nil))
	wantErr(t, x.recv(), -32601, "3")
}

// Invalid JSON is -32700 with a null id, and the next request is still answered.
func TestInvalidJSONThenServes(t *testing.T) {
	x := start(t, baseServer())
	x.send(`{this is not json`)
	wantErr(t, x.recv(), -32700, "null")
	x.send(rpc(t, 2, "ping", nil))
	wantPing(t, x.recv(), "2")
}

// A JSON array (a batch) is -32600 with a null id, and serving continues.
func TestBatchIsInvalidRequest(t *testing.T) {
	x := start(t, baseServer())
	x.send(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`)
	wantErr(t, x.recv(), -32600, "null")
	x.send(rpc(t, 2, "ping", nil))
	wantPing(t, x.recv(), "2")
}

// A line over MaxLine is -32600 with a null id; its tail is discarded, not parsed.
func TestOversizeLineDiscarded(t *testing.T) {
	x := start(t, baseServer())
	head := `{"jsonrpc":"2.0","id":9,"method":"ping","pad":"`
	tail := `"}`
	// Exactly MaxLine+1 content bytes: the smallest refused line.
	pad := strings.Repeat("a", MaxLine+1-len(head)-len(tail))
	x.send(head + pad + tail)
	wantErr(t, x.recv(), -32600, "null")
	x.send(rpc(t, 2, "ping", nil))
	// The next reply must be the ping: no extra error from the line's tail.
	wantPing(t, x.recv(), "2")
}

// A request of exactly MaxLine content bytes is still served.
func TestLineOfMaxLineServed(t *testing.T) {
	x := start(t, baseServer())
	head := `{"jsonrpc":"2.0","id":4,"method":"ping","pad":"`
	tail := `"}`
	pad := strings.Repeat("a", MaxLine-len(head)-len(tail))
	x.send(head + pad + tail)
	wantPing(t, x.recv(), "4")
}

// toolsFunc returns a Tools func over a mutex-guarded, replaceable slice.
func toolsFunc() (func() []Tool, func([]Tool)) {
	var mu sync.Mutex
	var cur []Tool
	get := func() []Tool {
		mu.Lock()
		defer mu.Unlock()
		return append([]Tool(nil), cur...)
	}
	set := func(ts []Tool) {
		mu.Lock()
		defer mu.Unlock()
		cur = ts
	}
	return get, set
}

// noop is a tool Call that returns an empty result.
func noop(context.Context, json.RawMessage) Result { return Result{} }

// tools/list lists every tool in order with all four hints, even when false.
func TestToolsListShapeAndOrder(t *testing.T) {
	get, set := toolsFunc()
	set([]Tool{
		{
			Name:        "first",
			Description: "The first tool.",
			InputSchema: map[string]any{
				"type":                 "object",
				"additionalProperties": false,
			},
			Annotations: Annotations{OpenWorld: true},
			Call:        noop,
		},
		{
			Name:        "second",
			Description: "The second tool.",
			InputSchema: map[string]any{"type": "object"},
			Annotations: Annotations{ReadOnly: true, Idempotent: true},
			Call:        noop,
		},
	})
	s := baseServer()
	s.Tools = get
	x := start(t, s)
	x.send(rpc(t, 1, "tools/list", nil))
	r := x.recv()
	list := asList(t, r.Result["tools"], "tools")
	if len(list) != 2 {
		t.Fatalf("got %d tools, want 2: %s", len(list), r.Raw)
	}
	first := asMap(t, list[0], "tools[0]")
	second := asMap(t, list[1], "tools[1]")
	if first["name"] != "first" || second["name"] != "second" {
		t.Fatalf("tool order wrong: %v, %v", first["name"], second["name"])
	}
	if first["description"] != "The first tool." {
		t.Fatalf("description = %v", first["description"])
	}
	schema := asMap(t, first["inputSchema"], "inputSchema")
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("inputSchema = %v", schema)
	}
	wantHints(t, first, false, false, false, true)
	wantHints(t, second, true, false, true, false)
}

// wantHints asserts a listed tool has exactly the four annotation hints, with these values.
func wantHints(t *testing.T, tool map[string]any, ro, de, id, ow bool) {
	t.Helper()
	a := asMap(t, tool["annotations"], "annotations")
	hints := map[string]bool{
		"readOnlyHint":    ro,
		"destructiveHint": de,
		"idempotentHint":  id,
		"openWorldHint":   ow,
	}
	if len(a) != len(hints) {
		t.Fatalf("annotations = %v, want exactly the four hints", a)
	}
	for k, v := range hints {
		got, ok := a[k]
		if !ok {
			t.Fatalf("annotations lack %s: %v", k, a)
		}
		if got != v {
			t.Fatalf("%s = %v, want %v", k, got, v)
		}
	}
}

// A tool with no InputSchema is listed with an empty object schema.
func TestToolsListDefaultsSchema(t *testing.T) {
	x := start(t, serverWith(Tool{Name: "bare", Call: noop}))
	x.send(rpc(t, 1, "tools/list", nil))
	list := asList(t, x.recv().Result["tools"], "tools")
	schema := asMap(t, asMap(t, list[0], "tools[0]")["inputSchema"], "inputSchema")
	if schema["type"] != "object" {
		t.Fatalf("inputSchema = %v, want an object schema", schema)
	}
}

// A request whose method is not a string is -32600 with the id echoed.
func TestMethodNotAString(t *testing.T) {
	x := start(t, baseServer())
	x.send(`{"jsonrpc":"2.0","id":11,"method":5}`)
	wantErr(t, x.recv(), -32600, "11")
}

// Blank lines get no reply.
func TestBlankLinesIgnored(t *testing.T) {
	x := start(t, baseServer())
	x.send("")
	x.send("  \t ")
	x.send(rpc(t, 2, "ping", nil))
	wantPing(t, x.recv(), "2")
}

// A final line with no trailing newline is still served, then EOF ends Serve.
func TestFinalLineWithoutNewline(t *testing.T) {
	var out strings.Builder
	in := strings.NewReader(rpc(t, 3, "ping", nil))
	if err := Serve(context.Background(), in, &out, baseServer()); err != nil {
		t.Fatalf("Serve returned %v, want nil", err)
	}
	wantPing(t, parse(t, strings.TrimSuffix(out.String(), "\n")), "3")
}

// errReader fails every read.
type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// A read error other than EOF ends Serve with that error.
func TestServeReturnsReadError(t *testing.T) {
	boom := errors.New("boom")
	err := Serve(context.Background(), errReader{boom}, io.Discard, baseServer())
	if !errors.Is(err, boom) {
		t.Fatalf("Serve returned %v, want %v", err, boom)
	}
}

// failWriter fails every write.
type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }

// A write error ends Serve with that error.
func TestServeReturnsWriteError(t *testing.T) {
	boom := errors.New("closed")
	in := strings.NewReader(rpc(t, 1, "ping", nil) + "\n")
	err := Serve(context.Background(), in, failWriter{boom}, baseServer())
	if !errors.Is(err, boom) {
		t.Fatalf("Serve returned %v, want %v", err, boom)
	}
}

// A result that cannot be encoded becomes an internal error (-32603) with the id kept.
func TestUnencodableResultIsInternalError(t *testing.T) {
	bad := Result{Structured: map[string]any{"c": make(chan int)}}
	x := start(t, serverWith(Tool{Name: "bad", Call: func(context.Context, json.RawMessage) Result {
		return bad
	}}))
	x.send(rpc(t, 4, "tools/call", map[string]any{"name": "bad"}))
	wantErr(t, x.recv(), -32603, "4")
	x.send(rpc(t, 5, "ping", nil))
	wantPing(t, x.recv(), "5")
}

// Tools is called again on each list, so a changed description shows on the next one.
func TestToolsListIsLive(t *testing.T) {
	get, set := toolsFunc()
	mk := func(desc string) []Tool {
		return []Tool{{
			Name:        "live",
			Description: desc,
			InputSchema: map[string]any{"type": "object"},
			Call:        noop,
		}}
	}
	set(mk("before"))
	s := baseServer()
	s.Tools = get
	x := start(t, s)
	desc := func() string {
		x.send(rpc(t, 1, "tools/list", nil))
		r := x.recv()
		list := asList(t, r.Result["tools"], "tools")
		return asMap(t, list[0], "tools[0]")["description"].(string)
	}
	if got := desc(); got != "before" {
		t.Fatalf("first list description = %q", got)
	}
	set(mk("after"))
	if got := desc(); got != "after" {
		t.Fatalf("second list description = %q, want the changed one", got)
	}
}

// callRecorder is a tool whose Call records the arguments it receives.
type callRecorder struct {
	mu    sync.Mutex
	args  json.RawMessage
	calls int
}

func (c *callRecorder) tool(name string, res Result) Tool {
	return Tool{
		Name:        name,
		Description: name,
		InputSchema: map[string]any{"type": "object"},
		Call: func(_ context.Context, args json.RawMessage) Result {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.args = args
			c.calls++
			return res
		},
	}
}

// serverWith returns a base server serving the given tools.
func serverWith(ts ...Tool) Server {
	s := baseServer()
	s.Tools = func() []Tool { return ts }
	return s
}

// tools/call passes the raw arguments to Call byte for byte.
func TestToolsCallPassesArgumentsVerbatim(t *testing.T) {
	rec := &callRecorder{}
	x := start(t, serverWith(rec.tool("echo", Result{Text: "ok"})))
	args := `{ "title" :"hi",  "n":[1, 2],"z":"\u00e9" }`
	x.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call",` +
		`"params":{"name":"echo","arguments":` + args + `}}`)
	r := x.recv()
	if r.Error != nil {
		t.Fatalf("tools/call failed: %s", r.Raw)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if string(rec.args) != args {
		t.Fatalf("args = %q, want %q", rec.args, args)
	}
}

// tools/call without arguments hands Call a nil value.
func TestToolsCallAbsentArgumentsAreNil(t *testing.T) {
	rec := &callRecorder{}
	x := start(t, serverWith(rec.tool("echo", Result{Text: "ok"})))
	x.send(rpc(t, 1, "tools/call", map[string]any{"name": "echo"}))
	r := x.recv()
	if r.Error != nil {
		t.Fatalf("tools/call failed: %s", r.Raw)
	}
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.calls != 1 {
		t.Fatalf("Call ran %d times, want 1", rec.calls)
	}
	if rec.args != nil {
		t.Fatalf("args = %q, want nil", rec.args)
	}
}

// A tool result has one text content item, structuredContent and isError.
func TestToolsCallResultShape(t *testing.T) {
	rec := &callRecorder{}
	res := Result{
		Structured: map[string]any{"exit": float64(0), "state": "delivered"},
		Text:       `{"exit":0,"state":"delivered"}`,
	}
	x := start(t, serverWith(rec.tool("ok", res)))
	x.send(rpc(t, 1, "tools/call", map[string]any{"name": "ok"}))
	r := x.recv()
	content := asList(t, r.Result["content"], "content")
	if len(content) != 1 {
		t.Fatalf("content has %d items, want 1: %s", len(content), r.Raw)
	}
	item := asMap(t, content[0], "content[0]")
	if item["type"] != "text" || item["text"] != res.Text {
		t.Fatalf("content[0] = %v", item)
	}
	sc := asMap(t, r.Result["structuredContent"], "structuredContent")
	if sc["state"] != "delivered" || sc["exit"] != float64(0) {
		t.Fatalf("structuredContent = %v", sc)
	}
	if v, ok := r.Result["isError"]; !ok || v != false {
		t.Fatalf("isError = %v (present %v), want false", v, ok)
	}
}

// structuredContent is left out when Structured is nil, and isError follows IsError.
func TestToolsCallNilStructuredAndIsError(t *testing.T) {
	rec := &callRecorder{}
	x := start(t, serverWith(rec.tool("bad", Result{Text: "it failed", IsError: true})))
	x.send(rpc(t, 1, "tools/call", map[string]any{"name": "bad"}))
	r := x.recv()
	if _, ok := r.Result["structuredContent"]; ok {
		t.Fatalf("structuredContent present for nil Structured: %s", r.Raw)
	}
	if r.Result["isError"] != true {
		t.Fatalf("isError = %v, want true", r.Result["isError"])
	}
	content := asList(t, r.Result["content"], "content")
	item := asMap(t, content[0], "content[0]")
	if item["type"] != "text" || item["text"] != "it failed" {
		t.Fatalf("content[0] = %v", item)
	}
}

// An unknown tool name is JSON-RPC error -32602, and no tool runs.
func TestToolsCallUnknownTool(t *testing.T) {
	rec := &callRecorder{}
	x := start(t, serverWith(rec.tool("known", Result{})))
	x.send(rpc(t, 5, "tools/call", map[string]any{"name": "nope"}))
	wantErr(t, x.recv(), -32602, "5")
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if rec.calls != 0 {
		t.Fatalf("a tool ran for an unknown name")
	}
}

// Params that are not an object, or a name that is missing or not a string, are -32602.
func TestToolsCallBadParams(t *testing.T) {
	cases := map[string]string{
		"params string":  `"echo"`,
		"params array":   `["echo"]`,
		"params number":  `5`,
		"params null":    `null`,
		"name missing":   `{"arguments":{}}`,
		"name number":    `{"name":5}`,
		"name null":      `{"name":null}`,
		"name object":    `{"name":{"a":1}}`,
		"empty params":   `{}`,
		"name array":     `{"name":["echo"]}`,
		"name bool":      `{"name":true}`,
		"name and extra": `{"name":7,"arguments":{}}`,
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			rec := &callRecorder{}
			x := start(t, serverWith(rec.tool("echo", Result{})))
			x.send(`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":` + params + `}`)
			wantErr(t, x.recv(), -32602, "6")
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if rec.calls != 0 {
				t.Fatalf("a tool ran for bad params")
			}
		})
	}
}

// tools/call with no params member at all is -32602.
func TestToolsCallNoParams(t *testing.T) {
	rec := &callRecorder{}
	x := start(t, serverWith(rec.tool("echo", Result{})))
	x.send(rpc(t, 8, "tools/call", nil))
	wantErr(t, x.recv(), -32602, "8")
}

// Tools is consulted on each call, so a tool added after start can be called.
func TestToolsCallUsesLiveTools(t *testing.T) {
	get, set := toolsFunc()
	s := baseServer()
	s.Tools = get
	x := start(t, s)
	x.send(rpc(t, 1, "tools/call", map[string]any{"name": "late"}))
	wantErr(t, x.recv(), -32602, "1")
	rec := &callRecorder{}
	set([]Tool{rec.tool("late", Result{Text: "hello"})})
	x.send(rpc(t, 2, "tools/call", map[string]any{"name": "late"}))
	r := x.recv()
	if r.Error != nil {
		t.Fatalf("late tool not callable: %s", r.Raw)
	}
}

// resources/list shows uri, name, description and mimeType for each resource.
func TestResourcesList(t *testing.T) {
	s := baseServer()
	s.Resources = []Resource{
		{URI: "yo-human://a", Name: "a", Description: "da", MIMEType: "text/markdown", Text: "A"},
		{URI: "yo-human://b", Name: "b", Description: "db", MIMEType: "text/plain", Text: "B"},
	}
	x := start(t, s)
	x.send(rpc(t, 1, "resources/list", nil))
	r := x.recv()
	list := asList(t, r.Result["resources"], "resources")
	if len(list) != 2 {
		t.Fatalf("got %d resources, want 2: %s", len(list), r.Raw)
	}
	for i, want := range s.Resources {
		got := asMap(t, list[i], "resources[i]")
		if got["uri"] != want.URI || got["name"] != want.Name ||
			got["description"] != want.Description || got["mimeType"] != want.MIMEType {
			t.Fatalf("resources[%d] = %v, want %+v", i, got, want)
		}
		if _, leaked := got["text"]; leaked {
			t.Fatalf("resources/list leaks the text: %v", got)
		}
	}
}

// resources/read of a known uri returns contents; an unknown uri is -32002.
func TestResourcesRead(t *testing.T) {
	s := baseServer()
	s.Resources = []Resource{
		{URI: "yo-human://a", Name: "a", MIMEType: "text/markdown", Text: "# hello"},
		{URI: "yo-human://b", Name: "b", MIMEType: "text/plain", Text: "second"},
	}
	x := start(t, s)
	x.send(rpc(t, 1, "resources/read", map[string]any{"uri": "yo-human://b"}))
	r := x.recv()
	contents := asList(t, r.Result["contents"], "contents")
	if len(contents) != 1 {
		t.Fatalf("contents has %d items, want 1: %s", len(contents), r.Raw)
	}
	c := asMap(t, contents[0], "contents[0]")
	if c["uri"] != "yo-human://b" || c["mimeType"] != "text/plain" || c["text"] != "second" {
		t.Fatalf("contents[0] = %v", c)
	}
	x.send(rpc(t, 2, "resources/read", map[string]any{"uri": "yo-human://zzz"}))
	wantErr(t, x.recv(), -32002, "2")
	// The server keeps serving after the refusal.
	x.send(rpc(t, 3, "ping", nil))
	wantPing(t, x.recv(), "3")
}

// resources/read with a uri that is missing or not a string is -32602.
func TestResourcesReadBadURI(t *testing.T) {
	cases := map[string]string{
		"missing":    `{}`,
		"number":     `{"uri":5}`,
		"null":       `{"uri":null}`,
		"no params":  ``,
		"not object": `"u://1"`,
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			s := baseServer()
			s.Resources = []Resource{{URI: "u://1", Name: "n", Text: "t"}}
			x := start(t, s)
			line := `{"jsonrpc":"2.0","id":6,"method":"resources/read"`
			if params != "" {
				line += `,"params":` + params
			}
			x.send(line + `}`)
			wantErr(t, x.recv(), -32602, "6")
		})
	}
}

// Arguments that are not an object reach Call unchanged.
func TestToolsCallNonObjectArgumentsPassThrough(t *testing.T) {
	for _, args := range []string{`"text"`, `[1, 2]`, `5`, `null`} {
		t.Run(args, func(t *testing.T) {
			rec := &callRecorder{}
			x := start(t, serverWith(rec.tool("echo", Result{Text: "ok"})))
			x.send(`{"jsonrpc":"2.0","id":1,"method":"tools/call",` +
				`"params":{"name":"echo","arguments":` + args + `}}`)
			if r := x.recv(); r.Error != nil {
				t.Fatalf("tools/call failed: %s", r.Raw)
			}
			rec.mu.Lock()
			defer rec.mu.Unlock()
			if string(rec.args) != args {
				t.Fatalf("args = %q, want %q", rec.args, args)
			}
		})
	}
}

// A nil Tools func means no tools: tools/list is an empty list.
func TestNilToolsMeansNoTools(t *testing.T) {
	s := baseServer()
	s.Tools = nil
	x := start(t, s)
	x.send(rpc(t, 1, "tools/list", nil))
	r := x.recv()
	if list := asList(t, r.Result["tools"], "tools"); len(list) != 0 {
		t.Fatalf("tools = %v, want an empty list", list)
	}
	x.send(rpc(t, 2, "tools/call", map[string]any{"name": "any"}))
	wantErr(t, x.recv(), -32602, "2")
}

// EOF on input makes Serve return nil.
func TestServeReturnsNilOnEOF(t *testing.T) {
	x := start(t, baseServer())
	x.send(rpc(t, 1, "ping", nil))
	wantPing(t, x.recv(), "1")
	if err := x.finish(); err != nil {
		t.Fatalf("Serve returned %v on EOF, want nil", err)
	}
}

// A cancelled ctx makes Serve return ctx.Err(), even when input never closes.
func TestServeReturnsCtxErrOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	inR, inW := io.Pipe() // never written, never closed
	t.Cleanup(func() { _ = inW.Close(); _ = inR.Close() })
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, inR, io.Discard, baseServer()) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, ctx.Err()) {
			t.Fatalf("Serve returned %v, want %v", err, ctx.Err())
		}
	case <-time.After(wait):
		t.Fatal("Serve did not return after ctx was cancelled")
	}
}

// A cancel seen after a call stops Serve before the next request: the call is answered,
// the ping after it is not, and Serve returns context.Canceled.
func TestCancelDuringACallStopsBeforeTheNextRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	canceller := Tool{
		Name:        "cancel",
		Description: "cancels the server's context",
		InputSchema: map[string]any{"type": "object"},
		Call: func(context.Context, json.RawMessage) Result {
			cancel()
			return Result{Text: "done"}
		},
	}
	in := strings.NewReader(
		rpc(t, 1, "tools/call", map[string]any{"name": "cancel"}) + "\n" +
			rpc(t, 2, "ping", nil) + "\n")
	var out strings.Builder
	err := Serve(ctx, in, &out, serverWith(canceller))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Serve returned %v, want context.Canceled", err)
	}
	lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d reply lines, want only the tools/call reply: %q", len(lines), lines)
	}
	if r := parse(t, lines[0]); string(r.ID) != "1" || r.Error != nil {
		t.Fatalf("reply = %s, want the tool result for id 1", r.Raw)
	}
}

// Every output line over a mixed session is one JSON object with jsonrpc 2.0.
func TestEveryOutputLineIsJSONRPC(t *testing.T) {
	rec := &callRecorder{}
	s := serverWith(rec.tool("ok", Result{Structured: map[string]any{"a": 1}, Text: "multi\nline"}))
	s.Resources = []Resource{{URI: "u://1", Name: "n", MIMEType: "text/plain", Text: "t\nu"}}
	x := start(t, s)
	reqs := []string{
		rpc(t, 1, "initialize", initParams(SupportedVersions[0])),
		rpc(t, nil, "notifications/initialized", nil),
		rpc(t, 2, "ping", nil),
		rpc(t, 3, "tools/list", nil),
		rpc(t, 4, "tools/call", map[string]any{"name": "ok"}),
		rpc(t, 5, "tools/call", map[string]any{"name": "missing"}),
		rpc(t, 6, "resources/list", nil),
		rpc(t, 7, "resources/read", map[string]any{"uri": "u://1"}),
		rpc(t, 8, "resources/read", map[string]any{"uri": "u://x"}),
		rpc(t, 9, "no/such", nil),
		`not json`,
		`[]`,
	}
	for _, line := range reqs {
		x.send(line)
	}
	// 11 replies: every request except the one notification.
	for i := 0; i < len(reqs)-1; i++ {
		line, ok := <-x.lines
		if !ok {
			t.Fatalf("output ended after %d lines", i)
		}
		if strings.ContainsAny(line, "\r\n") {
			t.Fatalf("line %d holds a raw newline: %q", i, line)
		}
		r := parse(t, line)
		if (r.Error == nil) == (r.Result == nil) {
			t.Fatalf("line %d needs exactly one of result and error: %q", i, line)
		}
	}
	if err := x.finish(); err != nil {
		t.Fatalf("Serve returned %v", err)
	}
	if extra, ok := <-x.lines; ok {
		t.Fatalf("unexpected extra output: %q", extra)
	}
}

// Requests are answered one at a time, in order: a ping waits for a blocked call.
func TestRequestsAnsweredInOrderOneAtATime(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	blocker := Tool{
		Name:        "block",
		Description: "blocks",
		InputSchema: map[string]any{"type": "object"},
		Call: func(context.Context, json.RawMessage) Result {
			close(started)
			<-release
			return Result{Text: "done"}
		},
	}
	x := start(t, serverWith(blocker))
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	x.send(rpc(t, 1, "tools/call", map[string]any{"name": "block"}))
	select {
	case <-started:
	case <-time.After(wait):
		t.Fatal("the blocking tool never started")
	}
	x.send(rpc(t, 2, "ping", nil))
	if r, ok := x.recvWithin(300 * time.Millisecond); ok {
		t.Fatalf("a reply arrived while the first call was blocked: %s", r.Raw)
	}
	close(release)
	first := x.recv()
	if string(first.ID) != "1" || first.Error != nil {
		t.Fatalf("first reply = %s, want the tool result for id 1", first.Raw)
	}
	wantPing(t, x.recv(), "2")
}
