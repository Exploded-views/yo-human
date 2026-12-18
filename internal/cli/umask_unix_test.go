//go:build unix

package cli

import (
	"os"
	"syscall"
	"testing"
)

// TestMain pins the umask before any test writes a file, so the host's umask
// cannot make the project files these tests write group-writable (private.go
// would then ignore them).
func TestMain(m *testing.M) {
	syscall.Umask(0o022)
	os.Exit(m.Run())
}

// The host umask must not decide whether the config files these tests write count as private.
func TestTheTestsRunUnderUmask022(t *testing.T) {
	old := syscall.Umask(0o022)
	syscall.Umask(old)
	if old != 0o022 {
		t.Fatalf("umask = %#o; want 0o022: this package's TestMain must pin it, or tests that write project files fail on a host whose umask lets the group write (private.go refuses those files)", old)
	}
}
