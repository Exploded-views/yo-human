package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

// admin is one admin command's streams and environment. The admin commands read only
// YH_DB_PATH, never the server's full configuration, so they run where the GitHub and Bark
// settings are not set. `check` learns whether a Bark channel is configured from what serve
// recorded in the database, not from its own environment.
type admin struct {
	name           string
	env            func(string) string
	stdout, stderr io.Writer
}

// errNoLiveToken is what `token revoke --name` finds when no live token has the name.
var errNoLiveToken = errors.New("no live token has that name")

// refusal is an error whose message is printed as it stands and exits ExitFailed: the command
// understood the request and the state of the database says no.
type refusal string

func (r refusal) Error() string { return string(r) }

// errDamaged is what `check` returns when SQLite's integrity check reports problems; the counts
// are still printed first.
var errDamaged = errors.New("the database failed its integrity check")

// errDegraded is what `check` returns when the database is sound but delivery is not.
var errDegraded = errors.New("delivery is not healthy: see the delivery lines on stdout")

// maxLiveStarters is the cap on live desk starters.
const maxLiveStarters = 2

func (a admin) say(format string, args ...any) {
	_, _ = fmt.Fprintf(a.stderr, "yo-human-hosted: "+format+"\n", args...)
}

func (a admin) usageErr(msg string) int {
	a.say("%s: %s", a.name, msg)
	return ExitUsage
}

// emptyFlags lists the flags of a parsed fs that were given with an empty value, as a script's
// unset variable gives them. A blank --db counts as empty.
func emptyFlags(fs *flag.FlagSet) []string {
	var names []string
	fs.Visit(func(f *flag.Flag) {
		if v := f.Value.String(); v == "" || (f.Name == "db" && blank(v)) {
			names = append(names, f.Name)
		}
	})
	return names
}

// checkDBPath refuses a badly written database path: in --db a usage error, and in a YH_DB_PATH
// that the command would use a bad configuration. A command without --db has nothing to check.
func (a admin) checkDBPath(fs *flag.FlagSet) (code int, stop bool) {
	if slices.Contains(emptyFlags(fs), "db") {
		return a.usageErr("--db is empty: give a path, or leave the flag out for $YH_DB_PATH"), true
	}
	f := fs.Lookup("db")
	if f == nil {
		return ExitOK, false
	}
	given := f.Value.String()
	if why := pathFault(given); why != "" {
		return a.usageErr("--db: " + why), true
	}
	if why := dbSettingFault(a.env("YH_DB_PATH")); given == "" && why != "" {
		a.say("%s: YH_DB_PATH: %s", a.name, why)
		return ExitConfig, true
	}
	return ExitOK, false
}

// parse reads fs from args. It returns the exit code and whether to stop: -h prints the flags
// and stops with ExitOK; a bad flag or a stray argument is a usage error, and checkDBPath has its
// say about the database path.
func (a admin) parse(fs *flag.FlagSet, args []string) (code int, stop bool) {
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		a.say("usage: %s", a.name)
		fs.SetOutput(a.stderr)
		fs.PrintDefaults()
		return ExitOK, true
	case err != nil:
		return a.usageErr(err.Error()), true
	case fs.NArg() > 0:
		return a.usageErr("takes no arguments beyond its flags"), true
	}
	return a.checkDBPath(fs)
}

// flags returns a flag set for the command with the --db flag, and the path flag's value.
func (a admin) flags() (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(a.name, flag.ContinueOnError)
	return fs, fs.String("db", "", "the database `path` (default $YH_DB_PATH, else /data/bus.db)")
}

// openDB is db.Open, and says so when that made a new database. It never names the path.
func (a admin) openDB(path string) (*db.DB, error) {
	d, err := db.Open(path)
	if err == nil && d.New() {
		a.say("%s: no database was there: made a new, empty one", a.name)
	}
	return d, err
}

// withDB opens the database and runs op on it, and turns what op returns into an exit code.
// With mustExist, a missing database is refused rather than created.
func (a admin) withDB(path string, mustExist bool, op func(*db.DB) error) int {
	if _, err := os.Stat(path); mustExist && err != nil {
		a.say("no database at the configured path (or it cannot be read); nothing was created")
		return ExitFailed
	}
	d, err := a.openDB(path)
	if err != nil {
		a.say("%v", err)
		return ExitStore
	}
	defer func() { _ = d.Close() }()
	return a.result(op(d))
}

func (a admin) result(err error) int {
	var ref refusal
	switch {
	case err == nil:
		return ExitOK
	case errors.As(err, &ref):
		a.say("%v", ref)
		return ExitFailed
	case errors.Is(err, db.ErrStarterCap):
		a.say("%d desk starters are already live; revoke one first (token revoke --name N)", maxLiveStarters)
		return ExitFailed
	case errors.Is(err, db.ErrDuetPortalLive):
		a.say("a Duet portal token is already live; pass --replace to revoke it and mint a new one")
		return ExitFailed
	case db.IsConflict(err):
		a.say("a live token with that name already exists")
		return ExitFailed
	case errors.Is(err, db.ErrPrefixTaken):
		a.say("that prefix already belongs to another session")
		return ExitFailed
	case errors.Is(err, db.ErrSessionFixed):
		a.say("that session is already registered under another crew or prefix; only its role can change")
		return ExitFailed
	case errors.Is(err, errDegraded):
		a.say("%v", err)
		return ExitDegraded
	case errors.Is(err, errNoLiveToken):
		a.say("%v", err)
		return ExitFailed
	default:
		a.say("%v", err)
		return ExitStore
	}
}

func now() time.Time { return time.Now().UTC() }
