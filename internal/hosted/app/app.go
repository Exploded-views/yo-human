// Package app is yo-human-hosted's composition root: it reads the environment and runs a
// subcommand.
package app

import (
	"fmt"
	"io"

	"github.com/Exploded-views/yo-human/internal/version"
)

// Exit codes, with the CLI's meanings (sysexits style).
const (
	ExitOK    = 0
	ExitUsage = 64
	// ExitFailed is a refusal: the command was understood and would not run (a name in use, the
	// starter cap, no such token, no database).
	ExitFailed = 69
	// ExitStore is a database that would not open or answer.
	ExitStore = 74
	// ExitInternal is serve or selfcheck failing in a way the caller cannot fix by changing its
	// input: a listener that would not bind, a bus that did not answer as it should.
	ExitInternal = 70
	// ExitDegraded is `check` finding the database sound but delivery not healthy: the channel is
	// refused, a message was refused in the last 24 hours, or a pending message is overdue. It
	// applies only when serve recorded a Bark channel: with none, check exits 0 and counts the queue.
	ExitDegraded = 1
	// ExitConfig is a configuration that is refused: the server does not start with it, and an admin
	// command does not run with a bad YH_DB_PATH that it would use.
	ExitConfig = 78
)

const usage = "usage: yo-human-hosted <command>\n\ncommands:\n  version    print the version\n  token      create, rotate, list and revoke node tokens and desk starters\n  registry   set and list the crews' sessions, prefixes and roles (the bus's registry)\n  check      check the database's integrity and count its rows; exit 1 while delivery is not healthy\n  outbox     outbox test: queue a test push, whose 2xx clears a broken channel\n  serve      run the MCP and approval listeners until SIGTERM or SIGINT\n  selfcheck  post an approval and a question, record Duet's words and read the answer, offline\n"

// Run executes yo-human-hosted with args (without the program name), reading configuration
// through env, and returns the exit code.
func Run(args []string, env func(string) string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, usage)
		return ExitUsage
	}
	switch args[0] {
	case "version":
		release, commit := version.Info()
		_, _ = fmt.Fprintf(stdout, "yo-human-hosted %s %s\n", release, commit)
		return ExitOK
	case "token":
		return runToken(args[1:], env, stdout, stderr)
	case "registry":
		return runRegistry(args[1:], env, stdout, stderr)
	case "check":
		return admin{name: "check", env: env, stdout: stdout, stderr: stderr}.check(args[1:])
	case "outbox":
		return runOutbox(args[1:], env, stdout, stderr)
	case "serve":
		return runServe(args[1:], env, stdout, stderr)
	case "selfcheck":
		return runSelfcheck(args[1:], stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "yo-human-hosted: unknown command %q\n\n%s", args[0], usage)
		return ExitUsage
	}
}
