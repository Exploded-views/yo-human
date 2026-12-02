package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const skillFile = "skills/reaching-your-human/SKILL.md"

// repoSkill reads the skill from the repo, whatever the working directory is (the sandbox
// changes it).
func repoSkill(t *testing.T) []byte {
	t.Helper()
	_, here, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot find the test file's directory")
	}
	b, err := os.ReadFile(filepath.Join(filepath.Dir(here), "..", "..", skillFile))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The embedded copy is byte-identical to the skill in the repo.
func TestMCPSkillEmbedEqualsTheRepoFile(t *testing.T) {
	want := repoSkill(t)
	if mcpSkillText != string(want) {
		t.Fatalf("internal/cli/skilltext/reaching-your-human.md differs from %s; copy the skill over it", skillFile)
	}
}

// initialize advertises resources and the instructions name the skill's URI.
func TestMCPInitializeAdvertisesResourcesAndNamesTheSkill(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	res := c.initialize()
	caps, _ := res["capabilities"].(map[string]any)
	if _, has := caps["resources"]; !has {
		t.Fatalf("capabilities = %v, want resources", caps)
	}
	instr, _ := res["instructions"].(string)
	if !strings.Contains(instr, "yo-human://skills/reaching-your-human") {
		t.Fatalf("instructions %q do not name the skill resource", instr)
	}
}

// resources/list has exactly the one skill.
func TestMCPResourcesListHasOnlyTheSkill(t *testing.T) {
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	m := c.request("resources/list", nil)
	res, _ := m["result"].(map[string]any)
	list := asAnySlice(res["resources"])
	if len(list) != 1 {
		t.Fatalf("resources/list = %v, want exactly one", m["_raw"])
	}
	r, _ := list[0].(map[string]any)
	want := map[string]string{
		"uri":         "yo-human://skills/reaching-your-human",
		"name":        "reaching-your-human",
		"mimeType":    "text/markdown",
		"description": "How to reach your human with these tools: levels, dedup, exit 75, confirm.",
	}
	for k, v := range want {
		if r[k] != v {
			t.Fatalf("resource %s = %v, want %q", k, r[k], v)
		}
	}
	if _, leaks := r["text"]; leaks {
		t.Fatalf("resources/list carries the text: %v", m["_raw"])
	}
}

// resources/read returns the repo file's bytes as text/markdown.
func TestMCPResourcesReadReturnsTheRepoFile(t *testing.T) {
	want := repoSkill(t) // before the sandbox changes directory
	notifySandbox(t)
	c := startMCP(t)
	c.initialize()
	m := c.request("resources/read", map[string]any{"uri": "yo-human://skills/reaching-your-human"})
	res, _ := m["result"].(map[string]any)
	contents := asAnySlice(res["contents"])
	if len(contents) != 1 {
		t.Fatalf("resources/read = %v, want one content", m["_raw"])
	}
	item, _ := contents[0].(map[string]any)
	if item["mimeType"] != "text/markdown" {
		t.Fatalf("mimeType = %v, want text/markdown", item["mimeType"])
	}
	if item["text"] != string(want) {
		t.Fatalf("the text read differs from %s", skillFile)
	}
}
