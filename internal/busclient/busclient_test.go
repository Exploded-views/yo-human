package busclient_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/busclient"
)

const token = "yhn_SECRETSECRETSECRET"

// serve starts a bus stand-in that answers every request with h.
func serve(t *testing.T, h http.HandlerFunc) *busclient.Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return client(t, srv.URL, time.Second)
}

func client(t *testing.T, url string, timeout time.Duration) *busclient.Client {
	t.Helper()
	c, err := busclient.New(url, token, timeout)
	if err != nil {
		t.Fatalf("New(%q): %v", url, err)
	}
	return c
}

func reply(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

func asErr(t *testing.T, err error) *busclient.Error {
	t.Helper()
	var be *busclient.Error
	if !errors.As(err, &be) {
		t.Fatalf("want a *busclient.Error, got %T %v", err, err)
	}
	return be
}

func TestNewRefuses(t *testing.T) {
	bad := map[string][2]string{
		"empty url":           {"", token},
		"empty token":         {"https://bus.example.com", ""},
		"not a url":           {"://x", token},
		"ftp":                 {"ftp://bus.example.com", token},
		"no host":             {"https://", token},
		"plain http remote":   {"http://bus.example.com", token},
		"plain http lan":      {"http://10.0.0.5:8080", token},
		"userinfo":            {"https://user:pw@bus.example.com", token},
		"localhost lookalike": {"http://localhost.evil.example", token},
	}
	for name, a := range bad {
		if _, err := busclient.New(a[0], a[1], time.Second); err == nil {
			t.Errorf("%s: New accepted it", name)
		} else if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "pw") {
			t.Errorf("%s: the error leaks a credential: %v", name, err)
		}
	}
	for _, u := range []string{"https://bus.example.com", "http://127.0.0.1:9", "http://localhost:9", "http://[::1]:9", "HTTP://LOCALHOST"} {
		if _, err := busclient.New(u, token, time.Second); err != nil {
			t.Errorf("New(%q): %v", u, err)
		}
	}
}

func TestRequestShape(t *testing.T) {
	var got struct {
		method, path string
		hdr          http.Header
		body         map[string]any
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.method, got.path, got.hdr = r.Method, r.URL.Path, r.Header.Clone()
		_ = json.NewDecoder(r.Body).Decode(&got.body)
		reply(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"v":1}}}`)
	}))
	defer srv.Close()
	for _, base := range []string{srv.URL, srv.URL + "/"} {
		if _, err := client(t, base, time.Second).Call(context.Background(), "post", map[string]any{"handle": "h1"}); err != nil {
			t.Fatal(err)
		}
		if got.method != "POST" || got.path != "/mcp" {
			t.Errorf("request line: %s %s", got.method, got.path)
		}
	}
	for h, want := range map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json", "Accept": "application/json, text/event-stream"} {
		if v := got.hdr.Get(h); v != want {
			t.Errorf("%s = %q, want %q", h, v, want)
		}
	}
	want := `{"id":1,"jsonrpc":"2.0","method":"tools/call","params":{"arguments":{"handle":"h1"},"name":"post"}}`
	b, _ := json.Marshal(got.body)
	if string(b) != want {
		t.Errorf("body = %s, want %s", b, want)
	}
}

func TestPathPrefixAndNilArgs(t *testing.T) {
	var path string
	var args any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		var body struct{ Params struct{ Arguments any } }
		_ = json.NewDecoder(r.Body).Decode(&body)
		args = body.Params.Arguments
		reply(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"v":1}}}`)
	}))
	defer srv.Close()
	if _, err := client(t, srv.URL+"/bus", time.Second).Call(context.Background(), "answers", nil); err != nil {
		t.Fatal(err)
	}
	if path != "/bus/mcp" {
		t.Errorf("path = %q", path)
	}
	if m, ok := args.(map[string]any); !ok || len(m) != 0 {
		t.Errorf("nil args went out as %#v, want {}", args)
	}
}

func TestStructuredResult(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"v\":9}"}],"structuredContent":{"v":1,"outcome":"created"}}}`)
	})
	got, err := c.Call(context.Background(), "post", nil)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil || m["outcome"] != "created" || m["v"] != float64(1) {
		t.Errorf("result = %s (%v), want the structured content", got, err)
	}
}

func TestTextContentFallback(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"image"},{"type":"text","text":"{\"v\":1,\"next\":4}"}]}}`)
	})
	got, err := c.Call(context.Background(), "answers", nil)
	if err != nil || !strings.Contains(string(got), `"next":4`) {
		t.Errorf("got %s, %v", got, err)
	}
}

func TestBusErrorCodes(t *testing.T) {
	for _, code := range []string{"invalid", "forbidden", "excluded_action", "standing", "not_approvable", "not_found", "internal", "stale_revision", "prefix_not_writer", "a_code_from_the_future"} {
		c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
			reply(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"`+code+`","what":"the field","valid":"a thing","fix":"do it"}}}}`)
		})
		_, err := c.Call(context.Background(), "post", nil)
		be := asErr(t, err)
		if be.Code != code || be.What != "the field" || be.Valid != "a thing" || be.Fix != "do it" {
			t.Errorf("%s: got %+v", code, be)
		}
		if !strings.Contains(be.Error(), code) {
			t.Errorf("%s: Error() = %q does not name the code", code, be.Error())
		}
	}
}

func TestBusErrorFromText(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"{\"v\":1,\"error\":{\"code\":\"not_found\",\"what\":\"id\",\"valid\":\"v\",\"fix\":\"f\"}}"}]}}`)
	})
	_, err := c.Call(context.Background(), "item", nil)
	if be := asErr(t, err); be.Code != "not_found" {
		t.Errorf("got %+v", be)
	}
}

func TestUnknownTool(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool \"nope\""}}`)
	})
	_, err := c.Call(context.Background(), "nope", nil)
	if be := asErr(t, err); be.Code != busclient.CodeUnknownTool {
		t.Errorf("got %+v", be)
	}
}

func TestOtherRPCErrorIsProtocol(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32600,"message":"bad request"}}`)
	})
	_, err := c.Call(context.Background(), "post", nil)
	if be := asErr(t, err); be.Code != busclient.CodeProtocol {
		t.Errorf("got %+v", be)
	}
}

func TestNon2xxIsUnreachable(t *testing.T) {
	for _, status := range []int{404, 413, 500, 502, 302} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			if status == 302 {
				http.Redirect(w, r, "https://elsewhere.example/mcp", status)
				return
			}
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"v":1}}}`)
		})
		_, err := c.Call(context.Background(), "post", nil)
		if be := asErr(t, err); be.Code != busclient.CodeUnreachable {
			t.Errorf("status %d: got %+v", status, be)
		}
	}
}

// A refused credential is the human's to fix, and nothing can have committed.
func TestRefusedTokenIsUnauthorized(t *testing.T) {
	for _, status := range []int{401, 403} {
		c := serve(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) })
		_, err := c.Call(context.Background(), "post", nil)
		be := asErr(t, err)
		wantWhat := fmt.Sprintf("the bus refused the token (HTTP %d)", status)
		wantFix := "tell the human: the node token is revoked, expired or not a node token; they issue a fresh one and store it with `yo-human secret set yh-bus-token`"
		if be.Code != busclient.CodeUnauthorized || be.What != wantWhat || be.Fix != wantFix {
			t.Errorf("status %d: got %+v", status, be)
		}
	}
}

func TestUnreachableWhenNothingListens(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := client(t, url, time.Second).Call(context.Background(), "post", nil)
	if be := asErr(t, err); be.Code != busclient.CodeUnreachable {
		t.Errorf("got %+v", be)
	}
}

func TestSlowServerTimesOut(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	start := time.Now()
	_, err := client(t, srv.URL, 50*time.Millisecond).Call(context.Background(), "post", nil)
	if be := asErr(t, err); be.Code != busclient.CodeTimeout {
		t.Errorf("got %+v", be)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("took %s", d)
	}
}

func TestCallerContextCancelIsNotATimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer srv.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client(t, srv.URL, time.Second).Call(ctx, "post", nil)
	if be := asErr(t, err); be.Code != busclient.CodeUnreachable {
		t.Errorf("got %+v", be)
	}
}

func TestProtocolErrors(t *testing.T) {
	bodies := map[string]string{
		"garbage":            `<html>not json`,
		"empty":              ``,
		"no result":          `{"jsonrpc":"2.0","id":1}`,
		"no content":         `{"jsonrpc":"2.0","id":1,"result":{}}`,
		"text is not json":   `{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"hello"}]}}`,
		"error without body": `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1}}}`,
		"error without code": `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"what":"x"}}}}`,
		"error not json":     `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"boom"}]}}`,
		"too large":          `{"jsonrpc":"2.0","id":1,"result":{"structuredContent":{"v":1,"pad":"` + strings.Repeat("x", 2<<20) + `"}}}`,
	}
	for name, body := range bodies {
		c := serve(t, func(w http.ResponseWriter, _ *http.Request) { reply(w, body) })
		_, err := c.Call(context.Background(), "post", nil)
		if be := asErr(t, err); be.Code != busclient.CodeProtocol {
			t.Errorf("%s: got %+v", name, be)
		}
	}
}

func TestStreamedBodyCutShortIsProtocolOrTimeout(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "500")
		_, _ = io.WriteString(w, `{"jsonrpc"`)
	})
	_, err := c.Call(context.Background(), "post", nil)
	if be := asErr(t, err); be.Code != busclient.CodeUnreachable && be.Code != busclient.CodeProtocol {
		t.Errorf("got %+v", be)
	}
}

// The token rides only in the Authorization header: no error, whatever the server echoes back,
// holds it, and none holds the raw text of a transport failure.
func TestTokenNeverInAnError(t *testing.T) {
	echo := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(500)
		_, _ = io.WriteString(w, r.Header.Get("Authorization"))
	}
	rpcEcho := func(w http.ResponseWriter, r *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool `+r.Header.Get("Authorization")+`"}}`)
	}
	garbageEcho := func(w http.ResponseWriter, r *http.Request) { reply(w, "not json "+r.Header.Get("Authorization")) }
	busEcho := func(w http.ResponseWriter, _ *http.Request) {
		reply(w, `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"invalid","what":"arguments","valid":"v","fix":"f"}}}}`)
	}
	for name, h := range map[string]http.HandlerFunc{"500": echo, "rpc": rpcEcho, "garbage": garbageEcho, "bus": busEcho} {
		_, err := serve(t, h).Call(context.Background(), "post", nil)
		be := asErr(t, err)
		all := be.Error() + be.Code + be.What + be.Valid + be.Fix
		if strings.Contains(all, token) || strings.Contains(all, "SECRET") || strings.Contains(all, "Bearer") {
			t.Errorf("%s: the error holds the token: %q", name, all)
		}
	}
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	_, err := client(t, url, time.Second).Call(context.Background(), "post", nil)
	if strings.Contains(asErr(t, err).Error(), "SECRET") {
		t.Error("the transport error holds the token")
	}
}
