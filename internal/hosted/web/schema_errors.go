package web

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// propertyName is the shape of every real property name. A key the caller sent is echoed only when
// it matches; any other key is "an unknown key", so a caller's text never comes back to it.
var propertyName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

const genericFix = "send every required argument, no others, each of the right type"

// toolArgs is what the error needs of a tool's input schema: each property's JSON type, and which
// are required.
type toolArgs struct {
	Properties map[string]struct {
		Type any `json:"type"`
	} `json:"properties"`
	Required []string `json:"required"`
}

// schemaErrorFor builds the invalid error for a call the input schema refused. It is built from the
// call's argument keys and JSON types and from the tool's registered schema, never from the SDK's
// text or from any value the caller sent. When the tool or its schema cannot be found it is the
// fixed text with no field.
func schemaErrorFor(ctx context.Context, next mcp.MethodHandler, req *mcp.CallToolRequest) *bus.Error {
	generic := &bus.Error{Code: bus.CodeInvalid, What: "arguments", Valid: "the tool's input schema, from tools/list", Fix: genericFix}
	if req == nil || req.Params == nil { // fail closed: never the SDK's text
		return generic
	}
	res, err := next(ctx, "tools/list", &mcp.ListToolsRequest{Session: req.Session, Params: &mcp.ListToolsParams{}})
	list, ok := res.(*mcp.ListToolsResult)
	if err != nil || !ok {
		return generic
	}
	for _, t := range list.Tools {
		if t.Name != req.Params.Name {
			continue
		}
		var ta toolArgs
		raw, _ := json.Marshal(t.InputSchema) // a schema is plain data; one that is not leaves ta empty
		if json.Unmarshal(raw, &ta) != nil || len(ta.Properties) == 0 {
			return generic
		}
		return ta.errorFor(req.Params.Arguments)
	}
	return generic
}

// errorFor names the first fault in a stable order: an unknown key, then a missing required key,
// then a wrong type, each in sorted order. valid lists the properties, the required ones marked.
func (ta toolArgs) errorFor(raw json.RawMessage) *bus.Error {
	e := &bus.Error{Code: bus.CodeInvalid, What: "arguments", Valid: ta.valid(), Fix: genericFix}
	given, isObject := objectOf(raw)
	if !isObject {
		e.Fix = "send the arguments as one JSON object"
		return e
	}
	keys := slices.Sorted(maps.Keys(given))
	for _, k := range keys {
		if _, known := ta.Properties[k]; known {
			continue
		}
		if !propertyName.MatchString(k) {
			e.What, e.Fix = "arguments: an unknown key", "drop the unknown argument"
			return e
		}
		e.What, e.Fix = "arguments."+k, "drop the argument "+k
		return e
	}
	for _, k := range slices.Sorted(slices.Values(ta.Required)) {
		if _, sent := given[k]; !sent {
			e.What, e.Fix = "arguments."+k, "add the required argument "+k
			return e
		}
	}
	for _, k := range keys {
		want := typeNames(ta.Properties[k].Type)
		if len(want) > 0 && !slices.ContainsFunc(kindsOf(given[k]), func(kind string) bool { return slices.Contains(want, kind) }) {
			e.What, e.Fix = "arguments."+k, "send "+k+" with the right type: "+strings.Join(want, " or ")
			return e
		}
	}
	return e
}

// objectOf is the arguments' top-level keys. Omitted arguments are {}, as the SDK validates them.
func objectOf(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, true
	}
	var m map[string]json.RawMessage
	return m, json.Unmarshal(raw, &m) == nil
}

// valid is the tool's property names, the required ones first and marked, then the rest, each sorted.
func (ta toolArgs) valid() string {
	var req, opt []string
	for k := range ta.Properties {
		if slices.Contains(ta.Required, k) {
			req = append(req, k+" (required)")
		} else {
			opt = append(opt, k)
		}
	}
	slices.Sort(req)
	slices.Sort(opt)
	return "the tool's arguments: " + strings.Join(append(req, opt...), ", ")
}

// typeNames is a schema's "type": one name, or a list of them. No type is no constraint.
func typeNames(t any) []string {
	if list, ok := t.([]any); ok {
		names := make([]string, len(list))
		for i, n := range list {
			names[i] = fmt.Sprint(n)
		}
		return names
	}
	if name, ok := t.(string); ok {
		return []string{name}
	}
	return nil
}

// kindsOf is the JSON types a raw value has: a whole number is both an integer and a number.
func kindsOf(raw json.RawMessage) []string {
	switch raw[0] {
	case '"':
		return []string{"string"}
	case '[':
		return []string{"array"}
	case '{':
		return []string{"object"}
	case 't', 'f':
		return []string{"boolean"}
	case 'n':
		return []string{"null"}
	}
	var f float64
	if json.Unmarshal(raw, &f) == nil && f == math.Trunc(f) {
		return []string{"integer", "number"}
	}
	return []string{"number"}
}
