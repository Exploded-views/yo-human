package app

import (
	"os"
	"strings"
	"testing"
)

// The way back to an earlier version runs on an older copy of the database, where a token revoked
// since is live again, so the CHANGELOG has to revoke before it starts that version.

// wayBack is the CHANGELOG's way back, up to the next numbered step, its lines joined.
func wayBack(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(strings.Join(strings.Fields(string(body)), " "), "To go back:")
	if !found {
		t.Fatal(`CHANGELOG.md has no way back: nothing says "To go back:"`)
	}
	steps, _, found := strings.Cut(after, " 3. ")
	if !found {
		t.Fatal(`CHANGELOG.md: no step "3. " follows the way back`)
	}
	return steps
}

func TestTheWayBackRevokesBeforeItStartsTheEarlierServe(t *testing.T) {
	steps := wayBack(t)
	revoke := strings.Index(steps, "revoke again every token")
	start := strings.Index(steps, "Start the earlier `serve`")
	if revoke < 0 || start < 0 || revoke > start {
		t.Errorf("revoking again is at %d and starting the earlier serve at %d, want both there, in that order", revoke, start)
	}
}
