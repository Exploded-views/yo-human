package cli

import (
	"strings"
	"testing"
)

// The substrings that find the two group headings in the usage. Headings start in column 0.
const (
	humanHeading  = "human owner"
	agentsHeading = "other agents"
)

// cmdLineIndex is the index of the usage line that starts a command entry (two spaces, the name, then
// a space or the end of the line), or -1.
func cmdLineIndex(lines []string, name string) int {
	for i, l := range lines {
		if l == "  "+name || strings.HasPrefix(l, "  "+name+" ") {
			return i
		}
	}
	return -1
}

// headingIndex is the index of the first column-0 line holding sub, or -1.
func headingIndex(lines []string, sub string) int {
	for i, l := range lines {
		if l != "" && l[0] != ' ' && strings.Contains(l, sub) {
			return i
		}
	}
	return -1
}

// Drift guard: a command registered in the table cannot be left out of the help (#97).
func TestHelpListsEveryRegisteredCommand(t *testing.T) {
	lines := strings.Split(usage, "\n")
	for name := range commands {
		expect(t, cmdLineIndex(lines, name) >= 0, "usage has no line for the command %q; list every registered command", name)
	}
}

// The hosted-bus commands are grouped by who the message reaches, so an agent writing to another agent
// does not pick post, which notifies the human owner (#97).
func TestHelpGroupsTheBusByAudience(t *testing.T) {
	lines := strings.Split(usage, "\n")
	human, agents := headingIndex(lines, humanHeading), headingIndex(lines, agentsHeading)
	expect(t, human >= 0, "usage has no heading naming the %q", humanHeading)
	expect(t, agents >= 0, "usage has no heading naming the %q", agentsHeading)
	if human < 0 || agents < 0 {
		return
	}
	for _, name := range []string{"post", "answers", "item", "reply"} {
		i := cmdLineIndex(lines, name)
		expect(t, i > human && i < agents, "%s is at line %d; want it after the human heading (%d) and before the agents heading (%d)", name, i, human, agents)
	}
	for _, name := range []string{"send", "inbox", "thread"} {
		i := cmdLineIndex(lines, name)
		expect(t, i > agents, "%s is at line %d; want it after the agents heading (%d)", name, i, agents)
	}
}

// post's own entry says it reaches the human and points to send for another agent (#97).
func TestPostHelpPointsToSend(t *testing.T) {
	lines := strings.Split(usage, "\n")
	start := cmdLineIndex(lines, "post")
	expect(t, start >= 0, "usage has no post entry")
	if start < 0 {
		return
	}
	entry := lines[start]
	for _, l := range lines[start+1:] {
		if !strings.HasPrefix(l, "   ") { // a continuation is indented deeper than a command line
			break
		}
		entry += "\n" + l
	}
	expect(t, strings.Contains(entry, "human") && strings.Contains(entry, "send"), "post entry %q; want it to say it reaches the human and to use send for another agent", entry)
}
