package app

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

const verbUsage = "usage: yo-human-hosted token <create|create-desk-starter|create-duet|list|revoke|rotate> [flags]"

// runToken runs `token <verb>`.
func runToken(args []string, env func(string) string, stdout, stderr io.Writer) int {
	a := admin{name: "token", env: env, stdout: stdout, stderr: stderr}
	if len(args) == 0 {
		return a.usageErr(verbUsage)
	}
	a.name = "token " + args[0]
	switch args[0] {
	case "create":
		return a.create(args[1:])
	case "create-desk-starter":
		return a.createStarter(args[1:])
	case "create-duet":
		return a.createDuet(args[1:])
	case "list":
		return a.list(args[1:])
	case "revoke":
		return a.revoke(args[1:])
	case "rotate":
		return a.rotate(args[1:])
	}
	return a.usageErr(verbUsage)
}

// rotate is `token rotate --session S`: in one step it revokes the session's live token and prints
// a new one under the same name, and only the new token.
func (a admin) rotate(args []string) int {
	fs, path := a.flags()
	session := fs.String("session", "", "the registered `session` whose token is rotated")
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	if !bus.ValidName(*session) {
		return a.usageErr("--session is required: the name of a registered session")
	}
	return a.withDB(dbPath(a.env, *path), true, func(d *db.DB) error {
		token, hash, _ := auth.Mint(auth.PrefixNode) // a fixed, valid prefix: Mint cannot fail
		if _, err := d.RotateSessionNode(*session, token[:8], hash, now()); err != nil {
			if errors.Is(err, db.ErrSessionUnregistered) {
				return refusal(notRegistered(*session) + "; then make its new token with token create --session " + *session +
					", because registering revokes the old one")
			}
			if errors.Is(err, bus.ErrNotFound) {
				return refusal("no live token for session " + *session + ": create one with token create --session " + *session)
			}
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, token)
		return nil
	})
}

// notRegistered is what a session token command says about a session with no registry row.
func notRegistered(session string) string {
	return "session " + session + " is not registered: register it first with registry set"
}

// createSession is `token create --session S [--name N]`: it mints the one live token for the
// registered session S, in S's crew. A missing database is refused: it has no registered session.
func (a admin) createSession(session, name string, path *string) int {
	if name == "" {
		name = session
	}
	return a.withDB(dbPath(a.env, *path), true, func(d *db.DB) error {
		token, hash, _ := auth.Mint(auth.PrefixNode) // a fixed, valid prefix: Mint cannot fail
		err := d.InsertSessionNode(name, session, token[:8], hash, now())
		switch {
		case errors.Is(err, bus.ErrNotFound):
			return refusal(notRegistered(session))
		case errors.Is(err, db.ErrSessionHasToken):
			return refusal("session " + session + " already has a live token: rotate it with token rotate --session " + session)
		case errors.Is(err, bus.ErrConflict):
			return refusal("the token name " + name + " is taken by a live token: pass a different --name")
		case err != nil:
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, token)
		return nil
	})
}

// createSessionChecked refuses a bad flag combination, each cause in its own message, then
// creates the session token.
func (a admin) createSessionChecked(session, name, swarm string, path *string) int {
	switch {
	case swarm != "":
		return a.usageErr("--session takes its crew from the registry, so it cannot be combined with --swarm")
	case !bus.ValidName(session):
		return a.usageErr("--session must be a valid name: lowercase letters, digits and hyphens, at most 63 characters")
	case name != "" && !bus.ValidName(name):
		return a.usageErr("--name must be a valid name: lowercase letters, digits and hyphens, at most 63 characters")
	}
	return a.createSession(session, name, path)
}

// create is `token create --name N --swarm S` (or `--session S [--name N]`): it prints the token,
// and only the token.
func (a admin) create(args []string) int {
	fs, path := a.flags()
	name, swarm := fs.String("name", "", "the node's `name`"), fs.String("swarm", "", "the swarm the node speaks for")
	session := fs.String("session", "", "bind the token to this registered `session`")
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	// An empty --session would otherwise mint a crew token, which may speak for every session.
	if empty := emptyFlags(fs); len(empty) > 0 {
		return a.usageErr("--" + empty[0] + " is empty: give a value, or leave the flag out")
	}
	if *session != "" {
		return a.createSessionChecked(*session, *name, *swarm, path)
	}
	if !bus.ValidName(*name) || !bus.ValidSwarm(*swarm) {
		return a.usageErr("--name and --swarm are required: lowercase letters, digits and hyphens, at most 63 characters, and the swarm not duet or human")
	}
	return a.withDB(dbPath(a.env, *path), false, func(d *db.DB) error {
		token, hash, _ := auth.Mint(auth.PrefixNode) // a fixed, valid prefix: Mint cannot fail
		if err := d.InsertNode(*name, *swarm, token[:8], hash, now()); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, token)
		return nil
	})
}

// createStarter is `token create-desk-starter --name N`.
func (a admin) createStarter(args []string) int {
	fs, path := a.flags()
	name := fs.String("name", "", "the starter's `name`")
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	if !bus.ValidName(*name) {
		return a.usageErr("--name is required: lowercase letters, digits and hyphens, at most 63 characters")
	}
	return a.withDB(dbPath(a.env, *path), false, func(d *db.DB) error {
		token, hash, _ := auth.Mint(auth.PrefixStarter) // a fixed, valid prefix: Mint cannot fail
		if err := d.InsertStarter(*name, token[:8], hash, now(), maxLiveStarters); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, token)
		return nil
	})
}

// mintToken is auth.Mint; a test replaces it to reach the failure path.
var mintToken = auth.Mint

// createDuet is `token create-duet --name N [--replace]`: it mints the one long-lived Duet token
// for the Cloudflare MCP portal's upstream bearer and prints it, and only it. One is live at a
// time; --replace revokes the live one in the same transaction.
func (a admin) createDuet(args []string) int {
	fs, path := a.flags()
	name := fs.String("name", "", "the portal token's `name`")
	replace := fs.Bool("replace", false, "revoke the live portal token in the same step")
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	if !bus.ValidName(*name) {
		return a.usageErr("--name is required: lowercase letters, digits and hyphens, at most 63 characters")
	}
	return a.withDB(dbPath(a.env, *path), false, func(d *db.DB) error {
		token, hash, err := mintToken(auth.PrefixDuetPortal)
		if err != nil {
			return err
		}
		if _, err := d.InsertDuetPortal(*name, token[:8], hash, now(), *replace); err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, token)
		return nil
	})
}

// list is `token list`: name, kind, swarm, session, the first 8 characters, created, last used and
// revoked, tab-separated. Never a hash or a token.
func (a admin) list(args []string) int {
	fs, path := a.flags()
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	return a.withDB(dbPath(a.env, *path), true, func(d *db.DB) error {
		rows, err := d.ListTokens()
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, "NAME\tKIND\tSWARM\tSESSION\tPREFIX\tCREATED\tLAST_USED\tREVOKED")
		for _, r := range rows {
			_, _ = fmt.Fprintf(a.stdout, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				r.Name, r.Kind, orDash(r.Swarm), orDash(r.Session), r.Shown, stamp(r.Created), stamp(r.LastUsed), stamp(r.Revoked))
		}
		return nil
	})
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func stamp(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

// revoke is `token revoke` with exactly one of --name, --desk-all and --duet-all.
func (a admin) revoke(args []string) int {
	fs, path := a.flags()
	name := fs.String("name", "", "revoke the node, desk starter or Duet portal token with this `name`")
	deskAll := fs.Bool("desk-all", false, "revoke every desk token and every desk starter")
	duetAll := fs.Bool("duet-all", false, "revoke every live Duet credential (the portal token)")
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	// An empty --name would otherwise drop out of the count, leaving --desk-all or --duet-all.
	if empty := emptyFlags(fs); len(empty) > 0 {
		return a.usageErr("--" + empty[0] + " is empty: give a value, or leave the flag out")
	}
	if !oneChosen(*name, *deskAll, *duetAll) {
		return a.usageErr("give exactly one of --name N (a valid name), --desk-all and --duet-all")
	}
	return a.withDB(dbPath(a.env, *path), true, func(d *db.DB) error { return revokeOp(d, *name, *deskAll, *duetAll) })
}

// oneChosen reports whether exactly one of the three revoke selectors is set, and a name is a
// valid one.
func oneChosen(name string, deskAll, duetAll bool) bool {
	chosen := 0
	for _, set := range []bool{name != "", deskAll, duetAll} {
		if set {
			chosen++
		}
	}
	return chosen == 1 && (name == "" || bus.ValidName(name))
}

func revokeOp(d *db.DB, name string, deskAll, duetAll bool) (err error) {
	switch {
	case deskAll:
		_, _, err = d.RevokeDesk(now())
	case duetAll:
		_, err = d.RevokeDuet(now())
	default:
		var ok bool
		if ok, err = d.Revoke(name, now()); err == nil && !ok {
			err = errNoLiveToken
		}
	}
	return err
}
