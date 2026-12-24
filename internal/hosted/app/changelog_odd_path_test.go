package app

import (
	"os"
	"strings"
	"testing"
)

// The refusal of an odd database path sends the operator to the CHANGELOG, so the order of the
// steps there is held: followed in the wrong order they lose or overwrite a database.

// oddPathEntry is the CHANGELOG entry about a refused odd path, its lines joined.
func oddPathEntry(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	const start = "\n- A database path with a quote or white space at an end is refused"
	_, after, found := strings.Cut(string(body), start)
	if !found {
		t.Fatalf("CHANGELOG.md has no entry that begins %q", start[1:])
	}
	entry, _, _ := strings.Cut(after, "\n- ")
	return strings.Join(strings.Fields(entry), " ")
}

// missingInOrder is the first phrase that text does not hold after the ones before it, or "".
func missingInOrder(text string, phrases ...string) string {
	for _, p := range phrases {
		_, after, found := strings.Cut(text, p)
		if !found {
			return p
		}
		text = after
	}
	return ""
}

func TestTheChangelogStepsForAnOddPathStandInOrder(t *testing.T) {
	entry := oddPathEntry(t)
	bad := missingInOrder(entry, "Stop `serve`", "copy the odd files out now", "`check` on the copy",
		"neither `serve` nor a replication", "to another folder and keep", "Then move `data/bus.db\"`")
	if bad != "" {
		t.Errorf("%q is missing from the entry, or stands too early: %q", bad, entry)
	}
	for _, want := range []string{"`data/bus.db\"-wal`", "`/data/bus.db-wal`", "never move a file over another one"} {
		if !strings.Contains(entry, want) {
			t.Errorf("the entry %q does not say %q", entry, want)
		}
	}
}
