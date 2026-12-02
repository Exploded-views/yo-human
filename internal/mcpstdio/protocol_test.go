package mcpstdio

import (
	"context"
	"strings"
	"testing"
)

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
	info := asMap(t, r.Result["serverInfo"], "serverInfo")
	if info["name"] != "testsrv" || info["version"] != "9.9.9" {
		t.Fatalf("serverInfo = %v", info)
	}
	if r.Result["instructions"] != "Read the levels first." {
		t.Fatalf("instructions = %v", r.Result["instructions"])
	}
}

// The oldest protocol version, 2024-11-05, is supported and echoed back.
func TestInitializeEchoesTheOldestVersion(t *testing.T) {
	x := start(t, baseServer())
	r := initialize(t, x, initParams("2024-11-05"))
	if got := r.Result["protocolVersion"]; got != "2024-11-05" {
		t.Fatalf("protocolVersion = %v, want 2024-11-05", got)
	}
}

// capabilities.resources is declared only when the server has a resource to serve.
func TestInitializeAdvertisesResourcesOnlyWhenThereAreSome(t *testing.T) {
	x := start(t, baseServer())
	caps := asMap(t, initialize(t, x, initParams(SupportedVersions[0])).Result["capabilities"], "caps")
	if _, has := caps["resources"]; has {
		t.Fatalf("capabilities = %v, want no resources without any", caps)
	}
	s := baseServer()
	s.Resources = []Resource{{URI: "u://1", Name: "n", Text: "t"}}
	x = start(t, s)
	caps = asMap(t, initialize(t, x, initParams(SupportedVersions[0])).Result["capabilities"], "caps")
	asMap(t, caps["resources"], "capabilities.resources")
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
