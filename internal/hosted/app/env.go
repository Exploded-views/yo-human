package app

import (
	"io"
	"os"
	"slices"
	"strings"
	"unicode"
)

// emptySetting is what Env returns for a strict setting that is set but empty. It holds a NUL
// byte, which no environment value can, and it is never printed.
const emptySetting = "\x00empty"

// strictSettings are the settings where writing one and leaving it empty must not mean its
// default: the open choice for the crew's token, the live database for the path, no crew behind
// the client wall.
var strictSettings = []string{"YH_CREW_SESSION_TOKENS", "YH_DB_PATH", "YH_WALLED_SWARMS"}

// namesNobody reports whether raw is a list that was written and names nobody: empty, or only
// commas and space.
func namesNobody(raw string) bool {
	blank := func(r rune) bool { return r == ',' || unicode.IsSpace(r) }
	return raw == emptySetting || (raw != "" && strings.TrimFunc(raw, blank) == "")
}

// emptyDBPathWhy is what is wrong with a YH_DB_PATH that is set but empty.
const emptyDBPathWhy = "is set but empty: write a path, or leave the setting out for /data/bus.db"

// dbPath is the database path: the --db flag, else YH_DB_PATH, else /data/bus.db. A YH_DB_PATH
// that is set but empty gives "", which opens nothing.
func dbPath(env func(string) string, flagValue string) string {
	if flagValue != "" {
		return flagValue
	}
	switch v := env("YH_DB_PATH"); v {
	case emptySetting:
		return ""
	case "":
		return "/data/bus.db"
	default:
		return v
	}
}

// databasePath is the configured database path, refusing a YH_DB_PATH that is set but empty.
func (l *loader) databasePath() string {
	if l.env("YH_DB_PATH") == emptySetting {
		l.fail("YH_DB_PATH", emptyDBPathWhy)
	}
	return dbPath(l.env, "")
}

// Env turns a lookup such as os.LookupEnv into the environment that Run and LoadConfig read.
func Env(lookup func(string) (string, bool)) func(string) string {
	return func(name string) string {
		v, ok := lookup(name)
		if ok && v == "" && slices.Contains(strictSettings, name) {
			return emptySetting
		}
		return v
	}
}

// Main is Run over the process's own environment.
func Main(args []string, stdout, stderr io.Writer) int {
	return Run(args, Env(os.LookupEnv), stdout, stderr)
}
