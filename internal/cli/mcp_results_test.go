package cli

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Exploded-views/yo-human/internal/channel"
)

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
	next, _ := r.sc["next"].(map[string]any)
	if do, _ := next["do"].(string); do == "" {
		t.Fatalf("no next step (an object with a non-empty do) in %s", r.raw)
	}
	expect(t, s.entries("queue") > 0, "nothing was queued")
}

// Parity: notify through MCP and `notify --json` with the same flags give the same object,
// apart from exit, id and dedup_key.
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
	// The object is the CLI's own, apart from exit and the fields that differ per message.
	for _, volatile := range []string{"exit", "id", "dedup_key"} {
		delete(viaMCP.sc, volatile)
		delete(viaCLI, volatile)
	}
	if !reflect.DeepEqual(viaMCP.sc, viaCLI) {
		t.Fatalf("MCP object %v (keys %v) differs from the CLI object %v (keys %v)",
			viaMCP.sc, keysOf(viaMCP.sc), viaCLI, keysOf(viaCLI))
	}
}

// A notify whose channels all fail for good is exit 69, an error result with status failed.
func TestMCPNotifyFailedIsAnError(t *testing.T) {
	_, fk := notifySandbox(t)
	failing(fk["phone"], channel.Permanent)
	failing(fk["pager"], channel.Permanent)
	c := startMCP(t)
	c.initialize()
	r := c.call("notify", map[string]any{"level": "page", "title": "disk", "ask": "free space?"})
	wantResult(t, "failed notify", r, ExitFailed, true)
	if r.status() != "failed" {
		t.Fatalf("status = %q, want failed\n%s", r.status(), r.raw)
	}
}

// resolve of a key that is already closed, or was never opened, is a noop with exit 0.
func TestMCPResolveNoopAndUnknownKey(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	wantResult(t, "open", c.call("notify", map[string]any{
		"level": "page", "title": "disk", "ask": "a", "dedup_key": "n1"}), ExitOK, false)
	wantResult(t, "close", c.call("resolve", map[string]any{"dedup_key": "n1"}), ExitOK, false)
	for _, key := range []string{"n1", "never-seen"} {
		r := c.call("resolve", map[string]any{"dedup_key": key})
		wantResult(t, "resolve "+key, r, ExitOK, false)
		if r.status() != "noop" {
			t.Fatalf("resolve %s: status = %q, want noop\n%s", key, r.status(), r.raw)
		}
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

// levels through MCP carries each level's sends, and page names its channels.
func TestMCPLevelsCarrySends(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	r := c.call("levels", map[string]any{})
	wantResult(t, "levels", r, ExitOK, false)
	levels := asAnySlice(r.sc["levels"])
	if len(levels) != 3 {
		t.Fatalf("got %d levels, want 3\n%s", len(levels), r.raw)
	}
	for _, l := range levels {
		level := l.(map[string]any)
		if _, ok := level["sends"].([]any); !ok {
			t.Fatalf("level %v has no sends array\n%s", level["name"], r.raw)
		}
		if level["name"] != "page" {
			continue
		}
		var channels []string
		for _, s := range level["sends"].([]any) {
			channels = append(channels, s.(map[string]any)["channel"].(string))
		}
		if !reflect.DeepEqual(channels, []string{"phone", "pager"}) {
			t.Fatalf("page sends to %v, want phone, pager\n%s", channels, r.raw)
		}
	}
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
	if sc["exit"] != json.Number("0") {
		t.Fatalf("structuredContent = %v, want exit 0", sc)
	}
	wantSDKSkill(t, ctx, cs)
	if err := cs.Close(); err != nil {
		t.Logf("close: %v", err)
	}
	wantServerExit(t, done)
}

// wantSDKSkill reads the skill resource through the SDK client.
func wantSDKSkill(t *testing.T, ctx context.Context, cs *mcp.ClientSession) {
	t.Helper()
	rd, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "yo-human://skills/reaching-your-human"})
	if err != nil || len(rd.Contents) != 1 || rd.Contents[0].MIMEType != "text/markdown" ||
		!strings.Contains(rd.Contents[0].Text, "reaching-your-human") {
		t.Fatalf("ReadResource = %+v (%v), want the skill as text/markdown", rd, err)
	}
}
