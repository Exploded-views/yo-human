package mcpstdio

import (
	"context"
	"encoding/json"
)

// handle parses one line and returns its reply, or nil for a notification.
func handle(ctx context.Context, line []byte, s Server) *response {
	if !json.Valid(line) {
		return fail(nil, codeParse, "parse error")
	}
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(line, &msg); err != nil || msg == nil {
		return fail(nil, codeInvalidRequest, "invalid request")
	}
	id, hasID := msg["id"]
	if !hasID || string(id) == "null" {
		return nil // a notification gets no reply, whatever its method
	}
	var method string
	if err := json.Unmarshal(msg["method"], &method); err != nil {
		return fail(id, codeInvalidRequest, "invalid request")
	}
	return dispatch(ctx, id, method, msg["params"], s)
}

// dispatch routes a request to its method.
func dispatch(ctx context.Context, id json.RawMessage, method string,
	params json.RawMessage, s Server) *response {
	switch method {
	case "initialize":
		return ok(id, initResult(params, s))
	case "ping":
		return ok(id, map[string]any{})
	case "tools/list":
		return ok(id, map[string]any{"tools": listTools(s)})
	case "tools/call":
		return callTool(ctx, id, params, s)
	case "resources/list":
		return ok(id, map[string]any{"resources": listResources(s)})
	case "resources/read":
		return readResource(id, params, s)
	}
	return fail(id, codeMethodNotFound, "method not found")
}

// initResult negotiates the version and describes the server.
func initResult(params json.RawMessage, s Server) map[string]any {
	version := SupportedVersions[0]
	var p struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	if json.Unmarshal(params, &p) == nil {
		for _, v := range SupportedVersions {
			if v == p.ProtocolVersion {
				version = v
			}
		}
	}
	caps := map[string]any{"tools": map[string]any{}}
	if len(s.Resources) > 0 {
		caps["resources"] = map[string]any{}
	}
	res := map[string]any{
		"protocolVersion": version,
		"capabilities":    caps,
		"serverInfo":      map[string]any{"name": s.Name, "version": s.Version},
	}
	if s.Instructions != "" {
		res["instructions"] = s.Instructions
	}
	return res
}

// tools returns the current tools.
func tools(s Server) []Tool {
	if s.Tools == nil {
		return nil
	}
	return s.Tools()
}

// listTools describes every tool, in order.
func listTools(s Server) []any {
	list := []any{}
	for _, t := range tools(s) {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		list = append(list, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": schema,
			"annotations": map[string]any{
				"readOnlyHint":    t.Annotations.ReadOnly,
				"destructiveHint": t.Annotations.Destructive,
				"idempotentHint":  t.Annotations.Idempotent,
				"openWorldHint":   t.Annotations.OpenWorld,
			},
		})
	}
	return list
}

// paramObject decodes params as a JSON object; it is nil when params is not one.
func paramObject(params json.RawMessage) map[string]json.RawMessage {
	var m map[string]json.RawMessage
	if json.Unmarshal(params, &m) != nil {
		return nil
	}
	return m
}

// paramString reads a string member of a params object.
func paramString(m map[string]json.RawMessage, key string) (string, bool) {
	var v string
	if string(m[key]) == "null" || json.Unmarshal(m[key], &v) != nil {
		return "", false
	}
	return v, true
}

// callTool runs the named tool and maps its Result.
func callTool(ctx context.Context, id json.RawMessage, params json.RawMessage,
	s Server) *response {
	m := paramObject(params)
	if m == nil {
		return fail(id, codeInvalidParams, "invalid params")
	}
	name, isString := paramString(m, "name")
	if !isString {
		return fail(id, codeInvalidParams, "invalid params")
	}
	if s.Call != nil {
		res, found := s.Call(ctx, name, m["arguments"])
		if !found {
			return fail(id, codeInvalidParams, "unknown tool")
		}
		return ok(id, toolResult(res))
	}
	for _, t := range tools(s) {
		if t.Name == name {
			return ok(id, toolResult(t.Call(ctx, m["arguments"])))
		}
	}
	return fail(id, codeInvalidParams, "unknown tool")
}

// toolResult maps a Result to its wire form.
func toolResult(r Result) map[string]any {
	res := map[string]any{
		"content": []any{map[string]any{"type": "text", "text": r.Text}},
		"isError": r.IsError,
	}
	if r.Structured != nil {
		res["structuredContent"] = r.Structured
	}
	return res
}

// listResources describes every resource, without its text.
func listResources(s Server) []any {
	list := []any{}
	for _, r := range s.Resources {
		list = append(list, map[string]any{
			"uri":         r.URI,
			"name":        r.Name,
			"description": r.Description,
			"mimeType":    r.MIMEType,
		})
	}
	return list
}

// readResource returns the text of the resource at the requested uri.
func readResource(id json.RawMessage, params json.RawMessage, s Server) *response {
	m := paramObject(params)
	if m == nil {
		return fail(id, codeInvalidParams, "invalid params")
	}
	uri, isString := paramString(m, "uri")
	if !isString {
		return fail(id, codeInvalidParams, "invalid params")
	}
	for _, r := range s.Resources {
		if r.URI == uri {
			return ok(id, map[string]any{"contents": []any{map[string]any{
				"uri": r.URI, "mimeType": r.MIMEType, "text": r.Text,
			}}})
		}
	}
	return fail(id, codeResourceNotFound, "resource not found")
}
