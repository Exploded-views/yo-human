package mcpstdio

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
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

// errReader fails every read.
type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// failWriter fails every write.
type failWriter struct{ err error }

func (f failWriter) Write([]byte) (int, error) { return 0, f.err }
