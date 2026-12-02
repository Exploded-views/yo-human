// Package mcpstdio is a small Model Context Protocol server for stdio. It speaks
// newline-delimited JSON-RPC 2.0 on an io.Reader and io.Writer and serves tools and
// resources that the caller hands it as plain funcs and values. It knows nothing of
// yo-human, and it imports only the standard library.
package mcpstdio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
)

// SupportedVersions are the protocol versions we speak, newest first.
var SupportedVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

// MaxLine is the longest request line accepted, in bytes, not counting the newline.
const MaxLine = 1 << 20

// JSON-RPC and MCP error codes.
const (
	codeParse            = -32700
	codeInvalidRequest   = -32600
	codeMethodNotFound   = -32601
	codeInvalidParams    = -32602
	codeResourceNotFound = -32002
)

// Annotations are always written in full: readOnlyHint, destructiveHint, idempotentHint
// and openWorldHint.
type Annotations struct{ ReadOnly, Destructive, Idempotent, OpenWorld bool }

// Tool is one callable tool.
type Tool struct {
	Name, Description string
	InputSchema       map[string]any // written as "inputSchema"
	Annotations       Annotations
	// Call runs the tool. args is the raw "arguments" value: an object, or nil when absent.
	Call func(ctx context.Context, args json.RawMessage) Result
}

// Result is a tools/call result: content is one text item holding Text;
// structuredContent is Structured when non-nil; isError is IsError.
type Result struct {
	Structured map[string]any
	Text       string
	IsError    bool
}

// Resource is one readable text resource.
type Resource struct{ URI, Name, Description, MIMEType, Text string }

// Server describes what Serve offers.
type Server struct {
	Name, Version, Instructions string
	// Tools is called on every tools/list and tools/call, so descriptions are live.
	// A nil Tools means no tools.
	Tools     func() []Tool
	Resources []Resource
}

// rpcError is the error member of a reply.
type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// response is one reply line. A nil ID marshals as null.
type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// fail builds an error reply.
func fail(id json.RawMessage, code int, msg string) *response {
	return &response{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: code, Message: msg}}
}

// ok builds a result reply.
func ok(id json.RawMessage, result any) *response {
	return &response{JSONRPC: "2.0", ID: id, Result: result}
}

// event is one thing the reader goroutine found on the input.
type event struct {
	line    []byte
	tooLong bool
	err     error
}

// readLine reads one line without its newline. A line over MaxLine content bytes is
// discarded as it is read, never buffered whole, and reported as tooLong.
func readLine(r *bufio.Reader) (line []byte, tooLong bool, err error) {
	var buf []byte
	n := 0
	for {
		chunk, rerr := r.ReadSlice('\n')
		n += len(chunk)
		buf = keep(buf, chunk, n)
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		if failed(rerr, n) {
			return nil, false, rerr
		}
		return finish(buf, chunk, n)
	}
}

// keep adds chunk to buf while the line, n bytes so far, can still be within MaxLine
// (plus its newline). Past that it drops everything it holds.
func keep(buf, chunk []byte, n int) []byte {
	if n > MaxLine+1 {
		return nil
	}
	return append(buf, chunk...)
}

// failed reports a read error that ends the input. A final line without a newline ends
// at io.EOF and is still a line; EOF with nothing read is the end.
func failed(err error, n int) bool {
	return err != nil && (!errors.Is(err, io.EOF) || n == 0)
}

// finish turns the bytes read for one line into its result: the line without its
// newline, or tooLong when it has more than MaxLine content bytes.
func finish(buf, chunk []byte, n int) ([]byte, bool, error) {
	if len(chunk) > 0 && chunk[len(chunk)-1] == '\n' {
		n--
		if buf != nil {
			buf = buf[:len(buf)-1]
		}
	}
	if n > MaxLine {
		return nil, true, nil
	}
	return buf, false, nil
}

// readLines feeds events to out until the input ends, then sends the error and stops.
// It also stops when done is closed. It may stay blocked on a read of in after Serve
// has returned: a blocking Read cannot be interrupted, so that goroutine ends when in
// next yields data or an error.
func readLines(in io.Reader, out chan<- event, done <-chan struct{}) {
	r := bufio.NewReaderSize(in, 64*1024)
	for {
		line, tooLong, err := readLine(r)
		select {
		case out <- event{line: line, tooLong: tooLong, err: err}:
		case <-done:
			return
		}
		if err != nil {
			return
		}
	}
}

// Serve answers requests from in on out, one at a time, until in reaches EOF (it
// returns nil) or ctx is done (it returns ctx.Err()). It writes nothing but JSON-RPC
// lines to out. When ctx ends while a read of in is blocked, Serve returns at once and
// the reading goroutine is left blocked until that read ends.
func Serve(ctx context.Context, in io.Reader, out io.Writer, s Server) error {
	events := make(chan event)
	done := make(chan struct{})
	defer close(done)
	go readLines(in, events, done)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case ev := <-events:
			if ev.err != nil {
				return endOfInput(ev.err)
			}
			if err := step(ctx, out, ev, s); err != nil {
				return err
			}
		}
	}
}

// endOfInput is what Serve returns when the input ends: nil for a clean EOF.
func endOfInput(err error) error {
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

// step handles one event and writes its reply, if it has one.
func step(ctx context.Context, out io.Writer, ev event, s Server) error {
	var resp *response
	switch {
	case ev.tooLong:
		resp = fail(nil, codeInvalidRequest, "invalid request")
	case len(bytes.TrimSpace(ev.line)) == 0:
		return nil
	default:
		resp = handle(ctx, ev.line, s)
	}
	if resp == nil {
		return nil
	}
	b := encode(resp)
	if b == nil {
		b = encode(fail(resp.ID, -32603, "internal error"))
	}
	_, err := out.Write(b)
	return err
}

// encode renders a reply as one line, newline included, without HTML escaping. It
// returns nil when the reply cannot be encoded.
func encode(resp *response) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(resp); err != nil {
		return nil
	}
	return buf.Bytes()
}

// handle parses one line and returns its reply, or nil for a notification.
func handle(ctx context.Context, line []byte, s Server) *response {
	if !json.Valid(line) {
		return fail(nil, codeParse, "parse error")
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(line, &msg); err != nil || msg == nil {
		return fail(nil, codeInvalidRequest, "invalid request")
	}
	id, hasID := msg["id"]
	if !hasID || string(id) == "null" {
		return nil // a notification gets no reply, whatever its method
	}
	var method string
	if err := json.Unmarshal(msg["method"], &method); err != nil {
		return fail(id, codeInvalidRequest, "invalid request")
	}
	return dispatch(ctx, id, method, msg["params"], s)
}

// dispatch routes a request to its method.
func dispatch(ctx context.Context, id json.RawMessage, method string,
	params json.RawMessage, s Server) *response {
	switch method {
	case "initialize":
		return ok(id, initResult(params, s))
	case "ping":
		return ok(id, map[string]any{})
	case "tools/list":
		return ok(id, map[string]any{"tools": listTools(s)})
	case "tools/call":
		return callTool(ctx, id, params, s)
	case "resources/list":
		return ok(id, map[string]any{"resources": listResources(s)})
	case "resources/read":
		return readResource(id, params, s)
	}
	return fail(id, codeMethodNotFound, "method not found")
}

// initResult negotiates the version and describes the server.
func initResult(params json.RawMessage, s Server) map[string]any {
	version := SupportedVersions[0]
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &p) == nil {
		for _, v := range SupportedVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
	}
	res := map[string]any{
		"protocolVersion": version,
		"capabilities": map[string]any{
			"tools":     map[string]any{},
			"resources": map[string]any{},
		},
		"serverInfo": map[string]any{"name": s.Name, "version": s.Version},
	}
	if s.Instructions != "" {
		res["instructions"] = s.Instructions
	}
	return res
}

// tools returns the current tools.
func tools(s Server) []Tool {
	if s.Tools == nil {
		return nil
	}
	return s.Tools()
}

// listTools describes every tool, in order.
func listTools(s Server) []any {
	list := []any{}
	for _, t := range tools(s) {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		list = append(list, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": schema,
			"annotations": map[string]any{
				"readOnlyHint":    t.Annotations.ReadOnly,
				"destructiveHint": t.Annotations.Destructive,
				"idempotentHint":  t.Annotations.Idempotent,
				"openWorldHint":   t.Annotations.OpenWorld,
			},
		})
	}
	return list
}

// paramObject decodes params as a JSON object; it is nil when params is not one.
func paramObject(params json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(params, &m) != nil {
		return nil
	}
	return m
}

// paramString reads a string member of a params object.
func paramString(m map[string]json.RawMessage, key string) (string, bool) {
	var v string
	if string(m[key]) == "null" || json.Unmarshal(m[key], &v) != nil {
		return "", false
	}
	return v, true
}

// callTool runs the named tool and maps its Result.
func callTool(ctx context.Context, id json.RawMessage, params json.RawMessage,
	s Server) *response {
	m := paramObject(params)
	if m == nil {
		return fail(id, codeInvalidParams, "invalid params")
	}
	name, isString := paramString(m, "name")
	if !isString {
		return fail(id, codeInvalidParams, "invalid params")
	}
	for _, t := range tools(s) {
		if t.Name == name {
			return ok(id, toolResult(t.Call(ctx, m["arguments"])))
		}
	}
	return fail(id, codeInvalidParams, "unknown tool")
}

// toolResult maps a Result to its wire form.
func toolResult(r Result) map[string]any {
	res := map[string]any{
		"content": []any{map[string]any{"type": "text", "text": r.Text}},
		"isError": r.IsError,
	}
	if r.Structured != nil {
		res["structuredContent"] = r.Structured
	}
	return res
}

// listResources describes every resource, without its text.
func listResources(s Server) []any {
	list := []any{}
	for _, r := range s.Resources {
		list = append(list, map[string]any{
			"uri":         r.URI,
			"name":        r.Name,
			"description": r.Description,
			"mimeType":    r.MIMEType,
		})
	}
	return list
}

// readResource returns the text of the resource at the requested uri.
func readResource(id json.RawMessage, params json.RawMessage, s Server) *response {
	m := paramObject(params)
	if m == nil {
		return fail(id, codeInvalidParams, "invalid params")
	}
	uri, isString := paramString(m, "uri")
	if !isString {
		return fail(id, codeInvalidParams, "invalid params")
	}
	for _, r := range s.Resources {
		if r.URI == uri {
			return ok(id, map[string]any{"contents": []any{map[string]any{
				"uri": r.URI, "mimeType": r.MIMEType, "text": r.Text,
			}}})
		}
	}
	return fail(id, codeResourceNotFound, "resource not found")
}
