//go:build e2e

package e2e

import (
	"context"
	"os/exec"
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
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "notify", Arguments: notifyArgs("mcp-1")})
	if err != nil {
		t.Fatalf("CallTool notify: %v", err)
	}
	wantNotifyResult(t, res, 0, "delivered")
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
	wantNotifyResult(t, res, 75, "queued")
	sc, _ := res.StructuredContent.(map[string]any)
	next, _ := sc["next"].(map[string]any)
	if do, _ := next["do"].(string); do == "" {
		t.Fatalf("no next step (an object with a non-empty do) in %v", sc)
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

// wantNotifyResult checks the structured exit and status, and that isError is false.
func wantNotifyResult(t *testing.T, res *mcp.CallToolResult, exit float64, status string) {
	t.Helper()
	sc, _ := res.StructuredContent.(map[string]any)
	if res.IsError || sc["exit"] != exit || sc["status"] != status {
		t.Fatalf("notify result = %+v (structured %v), want %s, exit %v, isError false", res, sc, status, exit)
	}
}
