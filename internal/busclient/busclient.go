// Package busclient is the CLI hosted target's one outbound HTTP client: it calls a tool on the
// hosted bus's MCP endpoint (stateless, JSON responses) and returns the tool's structured result,
// or a typed *Error. It imports only the standard library and no other package of this module, so
// it can move out with a one-line change. The bearer token is never put in an error.
package busclient

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Error codes the client itself raises. Every other code is the bus's own, passed through by name.
const (
	CodeUnreachable = "unreachable"
	CodeTimeout     = "timeout"
	CodeProtocol    = "protocol"
	CodeUnknownTool = "unknown_tool"
)

// Error is a refusal or failure of one call.
type Error struct{ Code, What, Valid, Fix string }

func (e *Error) Error() string { return "" }

// Client calls one bus.
type Client struct{}

// New builds a client for the bus at url with the node token.
func New(_, _ string, _ time.Duration) (*Client, error) { return nil, errors.New("not implemented") }

// Call runs one tool and returns its structured result.
func (c *Client) Call(_ context.Context, _ string, _ map[string]any) (json.RawMessage, error) {
	return nil, errors.New("not implemented")
}
