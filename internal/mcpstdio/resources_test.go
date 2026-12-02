package mcpstdio

import "testing"

// resources/list shows uri, name, description and mimeType for each resource.
func TestResourcesList(t *testing.T) {
	s := baseServer()
	s.Resources = []Resource{
		{URI: "yo-human://a", Name: "a", Description: "da", MIMEType: "text/markdown", Text: "A"},
		{URI: "yo-human://b", Name: "b", Description: "db", MIMEType: "text/plain", Text: "B"},
	}
	x := start(t, s)
	x.send(rpc(t, 1, "resources/list", nil))
	r := x.recv()
	list := asList(t, r.Result["resources"], "resources")
	if len(list) != 2 {
		t.Fatalf("got %d resources, want 2: %s", len(list), r.Raw)
	}
	for i, want := range s.Resources {
		got := asMap(t, list[i], "resources[i]")
		if got["uri"] != want.URI || got["name"] != want.Name ||
			got["description"] != want.Description || got["mimeType"] != want.MIMEType {
			t.Fatalf("resources[%d] = %v, want %+v", i, got, want)
		}
		if _, leaked := got["text"]; leaked {
			t.Fatalf("resources/list leaks the text: %v", got)
		}
	}
}

// resources/read of a known uri returns contents; an unknown uri is -32002.
func TestResourcesRead(t *testing.T) {
	s := baseServer()
	s.Resources = []Resource{
		{URI: "yo-human://a", Name: "a", MIMEType: "text/markdown", Text: "# hello"},
		{URI: "yo-human://b", Name: "b", MIMEType: "text/plain", Text: "second"},
	}
	x := start(t, s)
	x.send(rpc(t, 1, "resources/read", map[string]any{"uri": "yo-human://b"}))
	r := x.recv()
	contents := asList(t, r.Result["contents"], "contents")
	if len(contents) != 1 {
		t.Fatalf("contents has %d items, want 1: %s", len(contents), r.Raw)
	}
	c := asMap(t, contents[0], "contents[0]")
	if c["uri"] != "yo-human://b" || c["mimeType"] != "text/plain" || c["text"] != "second" {
		t.Fatalf("contents[0] = %v", c)
	}
	x.send(rpc(t, 2, "resources/read", map[string]any{"uri": "yo-human://zzz"}))
	wantErr(t, x.recv(), -32002, "2")
	// The server keeps serving after the refusal.
	x.send(rpc(t, 3, "ping", nil))
	wantPing(t, x.recv(), "3")
}

// resources/read with a uri that is missing or not a string is -32602.
func TestResourcesReadBadURI(t *testing.T) {
	cases := map[string]string{
		"missing":    `{}`,
		"number":     `{"uri":5}`,
		"null":       `{"uri":null}`,
		"no params":  ``,
		"not object": `"u://1"`,
	}
	for name, params := range cases {
		t.Run(name, func(t *testing.T) {
			s := baseServer()
			s.Resources = []Resource{{URI: "u://1", Name: "n", Text: "t"}}
			x := start(t, s)
			line := `{"jsonrpc":"2.0","id":6,"method":"resources/read"`
			if params != "" {
				line += `,"params":` + params
			}
			x.send(line + `}`)
			wantErr(t, x.recv(), -32602, "6")
		})
	}
}
