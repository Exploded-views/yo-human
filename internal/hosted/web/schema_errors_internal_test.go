package web

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const fixedValid = "the tool's input schema, from tools/list"

func listing(tools ...*mcp.Tool) mcp.MethodHandler {
	return func(context.Context, string, mcp.Request) (mcp.Result, error) {
		return &mcp.ListToolsResult{Tools: tools}, nil
	}
}

func callOf(name, args string) *mcp.CallToolRequest {
	return &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: name, Arguments: json.RawMessage(args)}}
}

// TestSchemaErrorFallsBackToTheFixedText: with no tool listing, no such tool, or a schema with no
// properties, the error is today's fixed text with no field.
func TestSchemaErrorFallsBackToTheFixedText(t *testing.T) {
	tool := func(schema any) *mcp.Tool { return &mcp.Tool{Name: "t", InputSchema: schema} }
	for name, next := range map[string]mcp.MethodHandler{
		"a failing list": func(context.Context, string, mcp.Request) (mcp.Result, error) { return nil, errors.New("down") },
		"a wrong result": func(context.Context, string, mcp.Request) (mcp.Result, error) { return &mcp.CallToolResult{}, nil },
		"no such tool":   listing(tool(map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}})),
		"no properties":  listing(tool(map[string]any{"type": "object"})),
		"a bad schema":   listing(tool(map[string]any{"properties": "x"})),
	} {
		req := callOf("other", `{"a":1}`)
		if name != "no such tool" {
			req = callOf("t", `{"a":1}`)
		}
		e := schemaErrorFor(context.Background(), next, req)
		if e.What != "arguments" || e.Valid != fixedValid || e.Fix != genericFix {
			t.Errorf("%s: %+v, want the fixed text", name, e)
		}
	}
}

// TestSchemaErrorFailsClosedOnANilCall: no call, or a call with no params, is the fixed text, never
// the SDK's own.
func TestSchemaErrorFailsClosedOnANilCall(t *testing.T) {
	for name, req := range map[string]*mcp.CallToolRequest{"nil call": nil, "nil params": {}} {
		e := schemaErrorFor(context.Background(), listing(), req)
		if e.What != "arguments" || e.Valid != fixedValid || e.Fix != genericFix {
			t.Errorf("%s: %+v, want the fixed text", name, e)
		}
	}
}

// TestSchemaErrorOmittedArgumentsAreEmpty: omitted or null arguments are {}, so the missing
// required key is named.
func TestSchemaErrorOmittedArgumentsAreEmpty(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}, "required": []string{"a"}}
	for _, args := range []string{"", "null"} {
		e := schemaErrorFor(context.Background(), listing(&mcp.Tool{Name: "t", InputSchema: schema}), callOf("t", args))
		if e.What != "arguments.a" {
			t.Errorf("arguments %q: %+v, want arguments.a", args, e)
		}
	}
}

func TestSchemaErrorForAnObjectlessCall(t *testing.T) {
	schema := map[string]any{"properties": map[string]any{"a": map[string]any{"type": "string"}}, "required": []string{"a"}}
	e := schemaErrorFor(context.Background(), listing(&mcp.Tool{Name: "t", InputSchema: schema}), callOf("t", `[1]`))
	if e.What != "arguments" || e.Valid != "the tool's arguments: a (required)" || e.Fix != "send the arguments as one JSON object" {
		t.Errorf("%+v", e)
	}
}

// TestSchemaErrorTypeLists: a type that is a list allows each of its names, and no type allows any.
func TestSchemaErrorTypeLists(t *testing.T) {
	ta := toolArgs{Properties: map[string]struct {
		Type any `json:"type"`
	}{"a": {Type: []any{"string", "null"}}, "b": {}}}
	if e := ta.errorFor(json.RawMessage(`{"a":null,"b":[1]}`)); e.What != "arguments" {
		t.Errorf("a null for string-or-null, any for no type: %+v", e)
	}
	e := ta.errorFor(json.RawMessage(`{"a":2}`))
	if e.What != "arguments.a" || e.Fix != "send a with the right type: string or null" {
		t.Errorf("%+v", e)
	}
}

func TestKindsOf(t *testing.T) {
	for raw, want := range map[string][]string{
		`1`: {"integer", "number"}, `1.5`: {"number"}, `"x"`: {"string"}, `[]`: {"array"},
		`{}`: {"object"}, `true`: {"boolean"}, `false`: {"boolean"}, `null`: {"null"},
	} {
		if got := kindsOf(json.RawMessage(raw)); !slices.Equal(got, want) {
			t.Errorf("kindsOf(%s) = %v, want %v", raw, got, want)
		}
	}
}
