package web_test

import (
	"strings"
	"testing"
)

// description is a node tool's description as a client lists it.
func description(t *testing.T, h *harness, tool string) string {
	t.Helper()
	for tl, err := range h.session(h.node).Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tl.Name == tool {
			return tl.Description
		}
	}
	t.Fatalf("no %s tool", tool)
	return ""
}

// sentenceWith is the first sentence of text that holds word, or "".
func sentenceWith(text, word string) string {
	for _, s := range strings.Split(text, ". ") {
		if strings.Contains(s, word) {
			return s
		}
	}
	return ""
}

func TestSendSaysARelayedWordFromASessionTokenChangesNoState(t *testing.T) {
	d := description(t, newHarness(t), "send")
	s := sentenceWith(d, "relayed")
	for _, want := range []string{"session token", "ack", "nack", "blocked", "done", "revoke", "stored", "changes no state"} {
		if !strings.Contains(s, want) {
			t.Errorf("the sentence about a relayed word %q lacks %q (description: %q)", s, want, d)
		}
	}
}
