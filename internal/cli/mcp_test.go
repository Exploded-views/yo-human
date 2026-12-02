package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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

// asAnySlice is v as a JSON array, or nil.
func asAnySlice(v any) []any {
	l, _ := v.([]any)
	return l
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
