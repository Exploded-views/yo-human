package main

import (
	"os"
	"testing"
	"time"
)

// Tests use a fake disk probe unless they set their own (stubProbe), so only the probe's own tests,
// which call diskProbe directly, write to disk.
func TestMain(m *testing.M) {
	probe = func(string) (time.Duration, error) { return time.Millisecond, nil }
	os.Exit(m.Run())
}
