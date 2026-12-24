package app

import (
	"os"
	"strings"
	"testing"
)

// The refusal of an odd database path sends the operator to the CHANGELOG, so the order of the
// steps there is held: followed in the wrong order they overwrite a database.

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

func TestTheChangelogSetsTheCleanPathAsideBeforeTheOddFileMoves(t *testing.T) {
	entry := oddPathEntry(t)
	aside := strings.Index(entry, "to another folder and keep")
	move := strings.Index(entry, "Then move `data/bus.db\"`")
	if aside < 0 || move < 0 || aside > move {
		t.Errorf("setting the clean path's files aside is at %d and moving the odd file at %d, want both there, in that order",
			aside, move)
	}
	if !strings.Contains(entry, "never move a file over another one") {
		t.Errorf("the entry %q does not say never to move a file over another one", entry)
	}
}
