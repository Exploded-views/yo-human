package app

import (
	"os"
	"strings"
	"testing"
)

// The way back to an earlier version runs on an older copy of the database, where a token revoked
// since is live again. The new version's `token list` shows which, but run on the copy it upgrades
// the copy, and the earlier version then refuses it: so the CHANGELOG has to list before the copy
// is put in place, and revoke before it starts the earlier version.

// wayBack is the way back in the CHANGELOG's upgrade order, up to the next numbered step, its
// lines joined.
func wayBack(t *testing.T) string {
	t.Helper()
	body, err := os.ReadFile("../../../CHANGELOG.md")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(strings.Fields(string(body)), " ")
	for _, mark := range []string{"So upgrade in this order:", "To go back:"} {
		_, after, found := strings.Cut(text, mark)
		if !found {
			t.Fatalf("CHANGELOG.md has no way back: nothing says %q", mark)
		}
		text = after
	}
	steps, _, found := strings.Cut(text, " 3. ")
	if !found {
		t.Fatal(`CHANGELOG.md: no step "3. " follows the way back`)
	}
	return steps
}

// firstOutOfOrder is the first phrase that text does not hold after the ones before it, or "".
func firstOutOfOrder(text string, phrases ...string) string {
	for _, p := range phrases {
		_, after, found := strings.Cut(text, p)
		if !found {
			return p
		}
		text = after
	}
	return ""
}

func TestTheWayBackListsAndRevokesBeforeItStartsTheEarlierServe(t *testing.T) {
	steps := wayBack(t)
	bad := firstOutOfOrder(steps, "Stop `serve` and anything else that has the database open",
		"new version's `token list`", "put a copy of your copy in their place",
		"revoke again every token", "Start the earlier `serve`")
	if bad != "" {
		t.Errorf("%q is missing from the way back, or stands too early: %q", bad, steps)
	}
}
