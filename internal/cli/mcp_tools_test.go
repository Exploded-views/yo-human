package cli

import (
	"reflect"
	"sort"
	"strings"
	"testing"
)

// The verb serves on stdin and stdout until EOF, then exits 0; serverInfo and instructions are set.
func TestMCPServesUntilEOF(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	res := c.initialize()
	info, _ := res["serverInfo"].(map[string]any)
	if info["name"] != "yo-human" {
		t.Fatalf("serverInfo = %v, want name yo-human", info)
	}
	if ins, _ := res["instructions"].(string); !strings.Contains(ins, "levels") {
		t.Fatalf("instructions = %q, want a non-empty text that mentions levels", ins)
	}
	if code := c.stop(); code != ExitOK {
		t.Fatalf("exit code %d after EOF, want 0", code)
	}
}

// --config is refused on mcp (it would be ignored), and the fix names YO_HUMAN_CONFIG.
func TestMCPRefusesTheConfigFlag(t *testing.T) {
	s, _ := notifySandbox(t)
	cfg := write(t, s.ownConfig("other.yaml"), notifyConfigBody)
	for _, args := range [][]string{{"mcp", "--config", cfg}, {"mcp", "--config=" + cfg}} {
		s.do("", args...).fails(t, strings.Join(args, " "), ExitUsage, "YO_HUMAN_CONFIG")
	}
}

// The verb takes no arguments.
func TestMCPTakesNoArguments(t *testing.T) {
	s, _ := notifySandbox(t)
	s.do("", "mcp", "extra").fails(t, "mcp extra", ExitUsage, "mcp takes no arguments")
}

// The usage lists the mcp command, and mcp answers --help.
func TestMCPIsInTheUsageAndHelp(t *testing.T) {
	s, _ := notifySandbox(t)
	r := s.do("", "help")
	expect(t, r.code == ExitOK && strings.Contains(r.out, "\n  mcp "), "help: %+v; want a line for mcp", r)
	r = s.do("", "mcp", "--help")
	expect(t, r.code == ExitOK && strings.Contains(r.out, "mcp"), "mcp --help: %+v; want exit 0 and the usage", r)
}

// The tools are exactly notify, levels, resolve and status, in that order.
func TestMCPListsFourToolsInOrder(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	_, tools := c.listRaw()
	var names []string
	for _, tool := range tools {
		names = append(names, tool["name"].(string))
	}
	want := []string{"notify", "levels", "resolve", "status"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
}

// Each tool carries the four annotation hints with its values.
func TestMCPToolAnnotations(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	_, tools := c.listRaw()
	cases := map[string][4]bool{ // readOnly, destructive, idempotent, openWorld
		"notify":  {false, false, false, true},
		"levels":  {false, false, false, true},
		"status":  {false, false, false, true},
		"resolve": {false, false, true, true},
	}
	for name, want := range cases {
		a, _ := toolByName(t, tools, name)["annotations"].(map[string]any)
		got := [4]any{a["readOnlyHint"], a["destructiveHint"], a["idempotentHint"], a["openWorldHint"]}
		if len(a) != 4 || got != [4]any{want[0], want[1], want[2], want[3]} {
			t.Errorf("%s annotations = %v, want readOnly,destructive,idempotent,openWorld = %v", name, a, want)
		}
	}
}

// Each input schema is an object that refuses unknown fields, with the documented properties.
func TestMCPInputSchemas(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	_, tools := c.listRaw()
	cases := []struct {
		tool     string
		props    map[string]string // name -> JSON type
		required []string
	}{
		{"notify", map[string]string{"level": "string", "title": "string", "body": "string", "ask": "string",
			"link": "string", "dedup_key": "string", "project": "string", "agent": "string",
			"confirm": "string"}, []string{"level", "title"}},
		{"resolve", map[string]string{"dedup_key": "string", "note": "string", "project": "string"},
			[]string{"dedup_key"}},
		{"status", map[string]string{"project": "string", "all": "boolean"}, nil},
		{"levels", map[string]string{}, nil},
	}
	for _, tc := range cases {
		schema, _ := toolByName(t, tools, tc.tool)["inputSchema"].(map[string]any)
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Errorf("%s schema = %v, want type object and additionalProperties false", tc.tool, schema)
		}
		props, _ := schema["properties"].(map[string]any)
		got := map[string]string{}
		for name, p := range props {
			pm, _ := p.(map[string]any)
			got[name], _ = pm["type"].(string)
		}
		if !reflect.DeepEqual(got, tc.props) {
			t.Errorf("%s properties = %v, want %v", tc.tool, got, tc.props)
		}
		var req []string
		for _, r := range asAnySlice(schema["required"]) {
			req = append(req, r.(string))
		}
		sort.Strings(req)
		if !reflect.DeepEqual(req, tc.required) {
			t.Errorf("%s required = %v, want %v", tc.tool, req, tc.required)
		}
	}
}

// descriptionOf is the description of the notify tool in a fresh tools/list.
func descriptionOf(t *testing.T, c *mcpClient) string {
	t.Helper()
	_, tools := c.listRaw()
	d, _ := toolByName(t, tools, "notify")["description"].(string)
	return d
}

// descLine is the line of a description that starts with name and a space.
func descLine(t *testing.T, desc, name string) string {
	t.Helper()
	for _, l := range strings.Split(desc, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), name+" (") {
			return strings.TrimSpace(l)
		}
	}
	t.Fatalf("description has no line for level %q:\n%s", name, desc)
	return ""
}

// The notify description has one line per level with its ask, quiet-hours rule and use_when.
func TestMCPNotifyDescriptionListsEveryLevel(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	desc := descriptionOf(t, c)
	want := map[string]string{
		"note":  "note (ask optional, quiet hours send): FYI only",
		"night": "night (ask required, quiet hours hold): can wait until morning",
		"page":  "page (ask required, quiet hours send): production is down",
	}
	for name, prefix := range want {
		line := descLine(t, desc, name)
		if !strings.HasPrefix(line, prefix) {
			t.Errorf("line for %s = %q, want it to start with %q", name, line, prefix)
		}
	}
}

// Only a level whose sends include critical or time-sensitive is marked as able to wake the human.
func TestMCPNotifyDescriptionMarksTheWakeUpLevel(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	desc := descriptionOf(t, c)
	const marker = "can wake the human"
	if !strings.Contains(descLine(t, desc, "page"), marker) {
		t.Errorf("page line lacks %q:\n%s", marker, desc)
	}
	for _, quiet := range []string{"note", "night"} {
		if strings.Contains(descLine(t, desc, quiet), marker) {
			t.Errorf("%s line has %q though it cannot wake anyone:\n%s", quiet, marker, desc)
		}
	}
}

// A confirm level shows needs confirm; the others do not.
func TestMCPNotifyDescriptionShowsConfirm(t *testing.T) {
	confirmSandbox(t)
	c := startMCP(t)
	c.initialize()
	desc := descriptionOf(t, c)
	if !strings.Contains(descLine(t, desc, "page"), "needs confirm") {
		t.Errorf("page line lacks needs confirm:\n%s", desc)
	}
	for _, other := range []string{"note", "night"} {
		if strings.Contains(descLine(t, desc, other), "needs confirm") {
			t.Errorf("%s line says needs confirm:\n%s", other, desc)
		}
	}
}

// An edit to the config between two lists shows in the second.
func TestMCPDescriptionFollowsTheConfig(t *testing.T) {
	s, _ := notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	if desc := descriptionOf(t, c); !strings.Contains(desc, "FYI only") {
		t.Fatalf("first description lacks the first use_when:\n%s", desc)
	}
	edited := strings.Replace(notifyConfigBody, `use_when: "FYI only"`, `use_when: "edited between lists"`, 1)
	write(t, s.userConfig(), edited)
	desc := descriptionOf(t, c)
	if !strings.Contains(desc, "edited between lists") || strings.Contains(desc, "FYI only") {
		t.Fatalf("second description does not show the edit:\n%s", desc)
	}
}

// YO_HUMAN_CONFIG names the config the MCP tools read: a level only that file defines shows in the
// levels tool and in the notify description, and the default config's levels do not need to.
func TestMCPReadsYoHumanConfig(t *testing.T) {
	s, _ := notifySandbox(t)
	other := write(t, s.ownConfig("other.yaml"), strings.Replace(notifyConfigBody,
		"  - name: night\n", "  - name: only-in-other\n    use_when: \"from the env file\"\n    send:\n      - { channel: phone, interruption: passive }\n  - name: night\n", 1))
	mustNotContain(t, "default config", notifyConfigBody, "only-in-other")
	t.Setenv("YO_HUMAN_CONFIG", other)
	c := startMCP(t)
	c.initialize()
	r := c.call("levels", map[string]any{})
	wantResult(t, "levels under YO_HUMAN_CONFIG", r, ExitOK, false)
	mustContain(t, "levels", r.raw, "only-in-other")
	mustContain(t, "notify description", descriptionOf(t, c), "only-in-other", "from the env file")
}

// No secret value and no secret name appears in tools/list, levels or status output.
func TestMCPLeaksNoSecretValueOrName(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	raw, _ := c.listRaw()
	outputs := []string{raw, c.call("levels", map[string]any{}).raw, c.call("status", map[string]any{}).raw}
	for i, out := range outputs {
		mustNotContain(t, "output "+string(rune('0'+i)), out, "FAKE-", "pd-critical", "ntfy-topic")
	}
}

// With an unreadable config, tools/list still works and says so; levels then fails with exit 78.
func TestMCPUnreadableConfig(t *testing.T) {
	s, _ := notifySandbox(t)
	write(t, s.userConfig(), "version: [")
	c := startMCP(t)
	c.initialize()
	desc := descriptionOf(t, c)
	mustContain(t, "notify description", desc, "could not be read", "levels")
	r := c.call("levels", map[string]any{})
	wantResult(t, "levels with a broken config", r, ExitConfig, true)
}
