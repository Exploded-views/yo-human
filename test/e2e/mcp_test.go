//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// connectMCP starts `yo-human mcp` in the sandbox and connects the official client to it.
func connectMCP(t *testing.T, sb *sandbox) (*mcp.ClientSession, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	cmd := exec.Command(binPath, "mcp")
	cmd.Dir, cmd.Env = sb.cwd, append(sb.env(), sb.extraEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	client := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatalf("connect to yo-human mcp: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, ctx
}

// notifyArgs are the arguments of the page-level notify the scenarios send.
func notifyArgs(key string) map[string]any {
	return map[string]any{"level": "page", "title": "Disk is full on build-7", "ask": "Free some space",
		"dedup_key": key, "project": "proj", "agent": "tester"}
}

// The built binary initializes, lists the four tools and delivers a notify through the TLS fakes.
func TestMCPDeliversThroughTheBinary(t *testing.T) {
	sb := newSandbox(t)
	sb.writeConfig(baseConfig)
	cs, ctx := connectMCP(t, sb)

	wantServerAndTools(ctx, t, cs)
	wantSkillResource(ctx, t, cs)
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: notifyArgs("mcp-1")})
	if err != nil {
		t.Fatalf("CallTool notify: %v", err)
	}
	wantNotifyResult(t, res, "0", "delivered")
	sb.ntfy.wantCount(t, 1)
	sb.bark.wantCount(t, 1)
	sb.pd.wantCount(t, 1)
}

// With every fake down, the notify is queued: exit 75 in the structured result, isError false.
func TestMCPQueuedWhenTheFakesAreDown(t *testing.T) {
	sb := newSandbox(t)
	sb.writeConfig(baseConfig)
	for _, f := range sb.fakesAll() {
		f.down(503)
	}
	cs, ctx := connectMCP(t, sb)
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: notifyArgs("mcp-2")})
	if err != nil {
		t.Fatalf("CallTool notify: %v", err)
	}
	wantNotifyResult(t, res, "75", "queued")
	sc, _ := res.StructuredContent.(map[string]any)
	next, _ := sc["next"].(map[string]any)
	if do, _ := next["do"].(string); do == "" {
		t.Fatalf("no next step (an object with a non-empty do) in %v", sc)
	}
}

// confirmConfig is baseConfig with confirm: true on the page level.
var confirmConfig = strings.Replace(baseConfig, "    use_when: \"Needs a human soon.\"\n",
	"    use_when: \"Needs a human soon.\"\n    confirm: true\n", 1)

// A confirm level without confirm is refused: isError, exit 64, and nothing reaches a fake.
func TestMCPConfirmRefusalIsAnError(t *testing.T) {
	sb := newSandbox(t)
	sb.writeConfig(confirmConfig)
	cs, ctx := connectMCP(t, sb)
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: notifyArgs("mcp-3")})
	if err != nil {
		t.Fatalf("CallTool notify: %v", err)
	}
	sc, _ := res.StructuredContent.(map[string]any)
	if !res.IsError || sc["exit"] != json.Number("64") {
		t.Fatalf("notify result = %+v (structured %v), want isError and exit 64", res, sc)
	}
	for _, f := range sb.fakesAll() {
		f.wantCount(t, 0)
	}
}

// With stdin as a plain stream, every line the binary writes to stdout is a JSON-RPC 2.0 reply,
// and it exits 0 once stdin closes.
func TestMCPStdoutIsOnlyJSONRPC(t *testing.T) {
	sb := newSandbox(t)
	sb.writeConfig(baseConfig)
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"notify","arguments":` +
			`{"level":"page","title":"t","ask":"a","dedup_key":"raw-1","project":"proj"}}}`,
	}, "\n") + "\n"
	p := sb.command(strings.NewReader(in), "mcp")
	must(t, p.cmd.Start())
	r := p.wait()
	r.wantExit(t, 0)
	lines := strings.Split(strings.TrimSuffix(r.out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d stdout lines, want 3 replies:\n%s", len(lines), r.out)
	}
	for _, line := range lines {
		var obj map[string]any
		if err := json.Unmarshal([]byte(line), &obj); err != nil || obj["jsonrpc"] != "2.0" {
			t.Fatalf("stdout line %q is not a JSON-RPC 2.0 object (%v)", line, err)
		}
	}
	// The third reply is the notify: not an error, exit 0 (read as a json.Number, as the SDK client
	// does), and each fake got exactly one delivery.
	dec := json.NewDecoder(strings.NewReader(lines[2]))
	dec.UseNumber()
	var reply struct {
		Result struct {
			IsError           bool           `json:"isError"`
			StructuredContent map[string]any `json:"structuredContent"`
		} `json:"result"`
	}
	must(t, dec.Decode(&reply))
	if reply.Result.IsError || reply.Result.StructuredContent["exit"] != json.Number("0") {
		t.Fatalf("tools/call reply %q, want isError false and structuredContent exit 0", lines[2])
	}
	for _, f := range sb.fakesAll() {
		f.wantCount(t, 1)
	}
}

// wantServerAndTools checks the server name and the four tools, in order.
func wantServerAndTools(ctx context.Context, t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	if info := cs.InitializeResult(); info == nil || info.ServerInfo == nil || info.ServerInfo.Name != "yo-human" {
		t.Fatalf("initialize result = %+v, want serverInfo.name yo-human", info)
	}
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
	}
	want := []string{"notify", "levels", "resolve", "status"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("tools = %v, want %v", names, want)
	}
}

// wantSkillResource reads the skill resource and checks its bytes against the repo file, found
// from this source file's directory so the working directory does not matter.
func wantSkillResource(ctx context.Context, t *testing.T, cs *mcp.ClientSession) {
	t.Helper()
	_, here, _, _ := runtime.Caller(0)
	want, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", "skills", "reaching-your-human", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	rd, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "yo-human://skills/reaching-your-human"})
	if err != nil || len(rd.Contents) != 1 || rd.Contents[0].MIMEType != "text/markdown" {
		t.Fatalf("ReadResource = %+v (%v), want one text/markdown content", rd, err)
	}
	if rd.Contents[0].Text != string(want) {
		t.Fatalf("the resource text differs from skills/reaching-your-human/SKILL.md")
	}
}

// wantNotifyResult checks the structured exit and status, and that isError is false.
func wantNotifyResult(t *testing.T, res *mcp.CallToolResult, exit json.Number, status string) {
	t.Helper()
	sc, _ := res.StructuredContent.(map[string]any)
	if res.IsError || sc["exit"] != exit || sc["status"] != status {
		t.Fatalf("notify result = %+v (structured %v), want %s, exit %v, isError false", res, sc, status, exit)
	}
}
