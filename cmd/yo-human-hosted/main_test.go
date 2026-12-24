package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runMain, set to 1, makes the test binary run the program instead of the tests.
const runMain = "YH_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMain) == "1" {
		main()     // exits
		os.Exit(3) // a main that returned must not start the tests again
	}
	os.Exit(m.Run())
}

// The program reads its environment through the guarded entry. There an empty
// YH_CREW_SESSION_TOKENS is the first fault; read unguarded it means not set, and the fault is the
// walled list. Both stop before anything is opened, and the database path is a temporary one, so a
// wrong program cannot reach a real database.
func TestTheProgramRefusesAnEmptyStrictSetting(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.CommandContext(context.Background(), os.Args[0], "serve")
	cmd.Env = []string{runMain + "=1",
		"YH_DB_PATH=" + filepath.Join(dir, "data", "bus.db"),
		"YH_CREW_SESSION_TOKENS=",
		"YH_WALLED_SWARMS=NOT A CREW",
		"YH_PUBLIC_URL=https://bus.example.org",
		"YH_OWNER_GITHUB_ID=12345",
		"YH_GITHUB_CLIENT_ID=client-id-FAKE",
		"YH_GITHUB_CLIENT_SECRET=GITHUB-SECRET-FAKE",
		"YH_WEBAUTHN_RP_ID=approve.example.org",
		"YH_APPROVE_ORIGIN=https://approve.example.org",
	}
	cmd.Dir = dir
	var errs strings.Builder
	cmd.Stderr = &errs
	err := cmd.Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 78 || !strings.Contains(errs.String(), "YH_CREW_SESSION_TOKENS") {
		t.Errorf("err = %v, stderr %q, want exit 78 naming YH_CREW_SESSION_TOKENS", err, errs.String())
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Errorf("the temporary folder holds %d files, err %v, want none", len(files), err)
	}
}
