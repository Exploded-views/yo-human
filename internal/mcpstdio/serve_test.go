package mcpstdio

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

// A read error other than EOF ends Serve with that error.
func TestServeReturnsReadError(t *testing.T) {
	boom := errors.New("boom")
	err := Serve(context.Background(), errReader{boom}, io.Discard, baseServer())
	if !errors.Is(err, boom) {
		t.Fatalf("Serve returned %v, want %v", err, boom)
	}
}

// A write error ends Serve with that error.
func TestServeReturnsWriteError(t *testing.T) {
	boom := errors.New("closed")
	in := strings.NewReader(rpc(t, 1, "ping", nil) + "\n")
	err := Serve(context.Background(), in, failWriter{boom}, baseServer())
	if !errors.Is(err, boom) {
		t.Fatalf("Serve returned %v, want %v", err, boom)
	}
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
