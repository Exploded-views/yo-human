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

// blank reports whether s holds nothing but white space and quote characters, which some tools
// pass on for an empty value.
func blank(s string) bool {
	return strings.TrimFunc(s, func(r rune) bool { return r == '"' || r == '\'' || unicode.IsSpace(r) }) == ""
}

// namesNobody reports whether raw is a list that was written and names nobody: empty, or blank
// but for its commas.
func namesNobody(raw string) bool {
	return raw == emptySetting || (raw != "" && blank(strings.ReplaceAll(raw, ",", "")))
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

// Env turns a lookup such as os.LookupEnv into the environment that Run and LoadConfig read. A
// blank YH_DB_PATH counts as empty: it would otherwise be taken as a file name.
func Env(lookup func(string) (string, bool)) func(string) string {
	return func(name string) string {
		v, ok := lookup(name)
		empty := v == "" || (name == "YH_DB_PATH" && blank(v))
		if ok && empty && slices.Contains(strictSettings, name) {
			return emptySetting
		}
		return v
	}
}

// Main is Run over the process's own environment.
func Main(args []string, stdout, stderr io.Writer) int {
	return Run(args, Env(os.LookupEnv), stdout, stderr)
}
