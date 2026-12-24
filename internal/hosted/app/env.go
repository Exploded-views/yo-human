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

// oddNameData ends a pathFault: a bus that has run with such a path has its data under that name.
// It points to the steps and names none itself, because doing the wrong one first could overwrite a
// database at the clean path.
const oddNameData = "; if the bus has run with this path before, its data is under the odd name: follow the steps in the CHANGELOG before you change the setting"

// pathFault is what is wrong with how a database path is written, or "": white space or a quote
// character at either end would name another file than the one meant. It never repeats the path.
func pathFault(p string) string {
	if strings.TrimSpace(p) != p {
		return "the path has white space at an end" + oddNameData
	}
	if strings.Trim(p, `"'`) != p {
		return "the path has quotes at one end or both" + oddNameData
	}
	return ""
}

// dbSettingFault is what is wrong with the YH_DB_PATH that Env returned, or "".
func dbSettingFault(v string) string {
	if v == emptySetting {
		return emptyDBPathWhy
	}
	return pathFault(v)
}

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

// databasePath is the configured database path, refusing a YH_DB_PATH that is set but empty or
// badly written.
func (l *loader) databasePath() string {
	if why := dbSettingFault(l.env("YH_DB_PATH")); why != "" {
		l.fail("YH_DB_PATH", why)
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
