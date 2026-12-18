//go:build unix

package config_test

import (
	"syscall"
	"testing"
)

// The host umask must not decide whether the config files these tests write count as private.
func TestTheTestsRunUnderUmask022(t *testing.T) {
	old := syscall.Umask(0o022)
	syscall.Umask(old)
	if old != 0o022 {
		t.Fatalf("umask = %#o; want 0o022: this package's TestMain must pin it, or tests that write project files fail on a host whose umask lets the group write (private.go refuses those files)", old)
	}
}
