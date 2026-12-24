package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// runMain, set to 1, makes the test binary run the program instead of the tests.
const runMain = "YH_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMain) == "1" {
		main() // exits
	}
	os.Exit(m.Run())
}

// The program reads its environment through the guarded entry, so a YH_DB_PATH that is set but
// empty stops it rather than meaning the default database.
func TestTheProgramRefusesAnEmptyDatabasePathSetting(t *testing.T) {
	cmd := exec.CommandContext(context.Background(), os.Args[0], "token", "list")
	cmd.Env = []string{runMain + "=1", "YH_DB_PATH="}
	cmd.Dir = t.TempDir()
	var errs strings.Builder
	cmd.Stderr = &errs
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 78 || !strings.Contains(errs.String(), "YH_DB_PATH") {
		t.Errorf("err = %v, stderr %q, want exit 78 naming YH_DB_PATH", err, errs.String())
	}
}
