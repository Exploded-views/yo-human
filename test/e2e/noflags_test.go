//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// exitUsage is cli.ExitUsage (internal/cli/exit.go): a refused call.
const exitUsage = 64

// The binary imports the testing package (for testing.Testing()), which registers the test flags
// only when testing.Init runs. The release binary must never run it: -test.v is an unknown
// command, not a Go test run, and the help does not list a test flag.
func TestTheBinaryHasNoTestFlags(t *testing.T) {
	sb := newSandbox(t)

	r := sb.run("-test.v")
	r.wantExit(t, exitUsage)
	all := r.out + r.errOut
	for _, bad := range []string{"=== RUN", "PASS"} {
		if strings.Contains(all, bad) {
			t.Errorf("-test.v output looks like Go test output (%q):\nstdout:\n%sstderr:\n%s", bad, r.out, r.errOut)
		}
	}

	h := sb.run("help")
	h.wantExit(t, 0)
	if help := h.out + h.errOut; strings.Contains(help, "-test.") {
		t.Errorf("help mentions a test flag:\n%s", help)
	}
}
