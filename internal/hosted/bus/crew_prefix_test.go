package bus_test

import (
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func TestValidPrefix(t *testing.T) {
	for _, ok := range []string{"a", "aa", "ab", "lead-a", "a1", "a-1"} {
		if !bus.ValidPrefix(ok) {
			t.Errorf("ValidPrefix(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "A", "1a", "aa-", "-e", "a_b", "a b", "aa\n", strings.Repeat("a", 33)} {
		if bus.ValidPrefix(bad) {
			t.Errorf("ValidPrefix(%q) = true", bad)
		}
	}
	if !bus.ValidPrefix(strings.Repeat("a", 32)) {
		t.Error("a 32 character prefix is refused")
	}
}
