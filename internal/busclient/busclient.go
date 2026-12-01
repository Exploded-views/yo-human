// Package busclient is the CLI hosted target's one outbound HTTP client: it calls a tool on the
// hosted bus's MCP endpoint (stateless, JSON responses) and returns the tool's structured result,
// or a typed *Error. It imports only the standard library and no other package of this module, so
// it can move out with a one-line change. The bearer token is never put in an error: the texts
// here are fixed, and nothing the server or the transport says is copied into one.
package busclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Error codes the client itself raises. Every other code is the bus's own, passed through by name.
const (
	CodeUnreachable  = "unreachable" // dial, TLS or a non-2xx answer other than 401 and 403
	CodeTimeout      = "timeout"     // the deadline passed; a write may have committed
	CodeProtocol     = "protocol"    // the answer was not the MCP shape
	CodeUnknownTool  = "unknown_tool"
	CodeUnauthorized = "unauthorized"
)

// maxReply caps what is read of one answer.
const maxReply = 1 << 20

// Error is a refusal or failure of one call: the bus's own error object, or the client's.
type Error struct{ Code, What, Valid, Fix string }

func (e *Error) Error() string { return e.Code + ": " + e.What + " (" + e.Fix + ")" }

// Client calls one bus.
type Client struct {
	endpoint string
	token    string
	timeout  time.Duration
	http     *http.Client
}

// New builds a client for the bus at base with the node token. It refuses an empty url or token, a
// url that is not http or https or that carries a user name, and plain http to anything but
// loopback. No error holds the token or the url.
func New(base, token string, timeout time.Duration) (*Client, error) {
	if base == "" || token == "" {
		return nil, errors.New("busclient: the bus url and the token are both required")
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil {
		return nil, errors.New("busclient: the bus url must be an http(s) URL with a host and no user name")
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
	case "http":
		if !loopback(u.Hostname()) {
			return nil, errors.New("busclient: plain http is only for a loopback bus; use https")
		}
	default:
		return nil, errors.New("busclient: the bus url must be an http(s) URL with a host and no user name")
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Path = strings.TrimRight(u.Path, "/") + "/mcp"
	u.RawQuery, u.Fragment = "", ""
	return &Client{endpoint: u.String(), token: token, timeout: timeout, http: &http.Client{
		// A redirect is never followed: it would carry the bearer token somewhere unplanned.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// loopback reports whether host names this machine.
func loopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

type rpcRequest struct {
	JSONRPC string     `json:"jsonrpc"`
	ID      int        `json:"id"`
	Method  string     `json:"method"`
	Params  callParams `json:"params"`
}

type callParams struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type rpcReply struct {
	Error  *struct{ Message string } `json:"error"`
	Result *struct {
		Content []struct {
			Type string
			Text string
		}
		StructuredContent json.RawMessage
		IsError           bool
	} `json:"result"`
}

// Call runs the tool with args (nil is none) under the client's timeout and returns its structured
// result: the JSON object the bus put in structuredContent, or the first text item that is JSON.
func (c *Client) Call(ctx context.Context, tool string, args map[string]any) (json.RawMessage, error) {
	if args == nil {
		args = map[string]any{}
	}
	body, _ := json.Marshal(rpcRequest{JSONRPC: "2.0", ID: 1, Method: "tools/call", Params: callParams{Name: tool, Arguments: args}})
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint, bytes.NewReader(body)) // the endpoint was parsed in New
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, statusError(resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxReply+1))
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if len(raw) > maxReply {
		return nil, protocol("the bus's answer is larger than 1 MiB")
	}
	return decode(raw)
}

// transportError classifies a failed round trip without copying the transport's text, which names
// the url.
func transportError(ctx context.Context, err error) *Error {
	var nerr net.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &nerr) && nerr.Timeout()) {
		return &Error{Code: CodeTimeout, What: "the bus did not answer in time",
			Valid: "an answer within the timeout", Fix: "retry the call"}
	}
	return &Error{Code: CodeUnreachable, What: "the bus cannot be reached", Valid: "a bus that answers over https",
		Fix: "check the bus url and the network, then retry"}
}

// statusError is a non-2xx answer. A 401 or 403 comes from the bus's own bearer check, before any
// tool runs, so nothing committed and a retry cannot succeed: it is the human's to fix.
func statusError(status int) *Error {
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return &Error{Code: CodeUnauthorized, What: fmt.Sprintf("the bus refused the token (HTTP %d)", status), Valid: "a live node token",
			Fix: "tell the human: the node token is revoked, expired or not a node token; they issue a fresh one and store it with `yo-human secret set yh-bus-token`"}
	}
	return &Error{Code: CodeUnreachable, What: fmt.Sprintf("the bus answered HTTP %d", status), Valid: "HTTP 200 with a JSON-RPC body",
		Fix: "check the bus url and that the bus is up, then retry"}
}

func protocol(what string) *Error {
	return &Error{Code: CodeProtocol, What: what, Valid: "a JSON-RPC 2.0 result with structured content",
		Fix: "retry; if it keeps happening the bus and this CLI disagree, so tell the owner"}
}

// decode turns the JSON-RPC answer into the tool's result or the bus's error.
func decode(raw []byte) (json.RawMessage, error) {
	var r rpcReply
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, protocol("the bus's answer is not JSON")
	}
	if r.Error != nil {
		if strings.HasPrefix(r.Error.Message, "unknown tool") {
			return nil, &Error{Code: CodeUnknownTool, What: "the bus has no such tool for this token", Valid: "a tool on the node's list",
				Fix: "check the tool name; the bus may not have this tool yet"}
		}
		return nil, protocol("the bus refused the request at the protocol level")
	}
	if r.Result == nil {
		return nil, protocol("the bus's answer has no result")
	}
	payload := payloadOf(r.Result.StructuredContent, r.Result.Content)
	if payload == nil {
		return nil, protocol("the bus's result holds no JSON object")
	}
	if !r.Result.IsError {
		return payload, nil
	}
	var body struct {
		Error struct{ Code, What, Valid, Fix string }
	}
	if json.Unmarshal(payload, &body) != nil || body.Error.Code == "" {
		return nil, protocol("the bus's error has no code")
	}
	return nil, &Error{Code: body.Error.Code, What: body.Error.What, Valid: body.Error.Valid, Fix: body.Error.Fix}
}

// payloadOf prefers the structured content, else the first text item that is a JSON object.
func payloadOf(structured json.RawMessage, content []struct{ Type, Text string }) json.RawMessage {
	if s := bytes.TrimSpace(structured); len(s) > 0 && s[0] == '{' {
		return structured
	}
	for _, c := range content {
		if t := strings.TrimSpace(c.Text); c.Type == "text" && strings.HasPrefix(t, "{") && json.Valid([]byte(t)) {
			return json.RawMessage(t)
		}
	}
	return nil
}
