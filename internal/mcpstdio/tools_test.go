package mcpstdio

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
)

// With Server.Call set, tools/call runs the tool through it and never calls Tools.
func TestToolsCallDoesNotListTools(t *testing.T) {
	var lists atomic.Int32
	s := baseServer()
	s.Tools = func() []Tool { lists.Add(1); return nil }
	s.Call = func(_ context.Context, name string, args json.RawMessage) (Result, bool) {
		if name != "known" {
			return Result{}, false
		}
		return Result{Text: string(args)}, true
	}
	x := start(t, s)
	x.send(rpc(t, 1, "tools/call", map[string]any{"name": "known", "arguments": map[string]any{"a": 1}}))
	r := x.recv()
	content := asList(t, r.Result["content"], "content")
	if text := asMap(t, content[0], "content[0]")["text"]; text != `{"a":1}` {
		t.Fatalf("text = %v, want the arguments handed to Call", text)
	}
	x.send(rpc(t, 2, "tools/call", map[string]any{"name": "nope"}))
	wantErr(t, x.recv(), -32602, "2")
	if n := lists.Load(); n != 0 {
		t.Fatalf("Tools was called %d times by tools/call, want 0", n)
	}
}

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

// tools/call passes the raw arguments to Call byte for byte.
func TestToolsCallPassesArgumentsVerbatim(t *testing.T) {
	rec := &callRecorder{}
	x := start(t, serverWith(rec.tool("echo", Result{Text: "ok"})))
	args := `{ "title" :"hi",  "n":[1, 2],"z":"é" }`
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
