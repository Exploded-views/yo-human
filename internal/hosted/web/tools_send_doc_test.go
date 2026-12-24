package web_test

import (
	"regexp"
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
		if !hasWords(s, want) {
			t.Errorf("the sentence about a relayed word %q lacks %q (description: %q)", s, want, d)
		}
	}
}

// hasWords reports whether text holds words as whole words, so that "nack" is not an "ack".
func hasWords(text, words string) bool {
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(words) + `\b`).MatchString(text)
}

func TestViaSaysARelayFromASessionTokenChangesNoState(t *testing.T) {
	_, props := requiredFields(t, newHarness(t), "send")
	via, _ := props["via"].(obj)
	d, _ := via["description"].(string)
	for _, want := range []string{"session token", "changes no state"} {
		if !hasWords(d, want) {
			t.Errorf("via's description %q lacks %q", d, want)
		}
	}
}
