package db_test

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestCrewReadsSeekAnIndex: no crew read scans crew_messages (with or without a covering index);
// every access of it is a SEARCH.
func TestCrewReadsSeekAnIndex(t *testing.T) {
	d, _ := openTemp(t)
	plans, err := d.CrewPlans(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"latest", "at", "setState", "replyCount", "replies", "byScope", "lastSeq", "inboxScan", "inbox"} {
		plan, ok := plans[name]
		if !ok {
			t.Errorf("%s: no plan", name)
			continue
		}
		text := strings.Join(plan, "\n")
		if slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "SCAN crew_messages") || strings.Contains(l, "SCAN r") }) {
			t.Errorf("%s scans the table:\n%s", name, text)
		}
		if !slices.ContainsFunc(plan, func(l string) bool { return strings.Contains(l, "SEARCH") }) {
			t.Errorf("%s has no SEARCH line:\n%s", name, text)
		}
		for _, l := range plan {
			if strings.Contains(l, "crew_messages") && !strings.Contains(l, "SEARCH") {
				t.Errorf("%s reaches crew_messages other than by SEARCH: %s\n%s", name, l, text)
			}
		}
	}
}
