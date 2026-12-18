//go:build unix

package cli

import (
	"syscall"
	"testing"
)

// init pins the umask before any TestMain or test runs, so the host's umask
// cannot make the project files these tests write group-writable (private.go
// would then ignore them). It is an init and not a TestMain because a package
// may have only one TestMain, and this package's belongs to the test-time work.
func init() {
	syscall.Umask(0o022)
}

// The host umask must not decide whether the config files these tests write count as private.
func TestTheTestsRunUnderUmask022(t *testing.T) {
	old := syscall.Umask(0o022)
	syscall.Umask(old)
	if old != 0o022 {
		t.Fatalf("umask = %#o; want 0o022: this file's init must pin it, or tests that write project files fail on a host whose umask lets the group write (private.go refuses those files)", old)
	}
}
