package app

import (
	"fmt"
	"io"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
)

const registryUsageText = "usage: yo-human-hosted registry <set|list> [flags]"

// runRegistry runs `registry <verb>`: the crews' registry projection (M3.5 slice s1). It is a
// local admin command, used by the packet's token step, and there is no MCP tool for it.
func runRegistry(args []string, env func(string) string, stdout, stderr io.Writer) int {
	a := admin{name: "registry", env: env, stdout: stdout, stderr: stderr}
	if len(args) == 0 {
		return a.usageErr(registryUsageText)
	}
	a.name = "registry " + args[0]
	switch args[0] {
	case "set":
		return a.registrySet(args[1:])
	case "list":
		return a.registryList(args[1:])
	}
	return a.usageErr(registryUsageText)
}

// registrySet is `registry set --crew C --session S --prefix P --role member|lead`. A session has
// one crew and one prefix for good, and a prefix belongs to one session fleet-wide: setting a
// session again changes only its role.
func (a admin) registrySet(args []string) int {
	fs, path := a.flags()
	crew, session := fs.String("crew", "", "the session's crew, which is the swarm of its node token"), fs.String("session", "", "the session's `name`")
	prefix, role := fs.String("prefix", "", "the session's id prefix, unique fleet-wide"), fs.String("role", "", "member or lead")
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	if msg := registryFlagError(*crew, *session, *prefix, *role); msg != "" {
		return a.usageErr(msg)
	}
	r := bus.Registered{Session: *session, Crew: *crew, Prefix: *prefix, Role: bus.Role(*role)}
	return a.withDB(dbPath(a.env, *path), false, func(d *db.DB) error { return d.SetRegistry(r) })
}

// registryFlagError names the first flag whose value is not valid, or is "".
func registryFlagError(crew, session, prefix, role string) string {
	switch {
	case !bus.ValidName(session) || bus.ReservedSession(session):
		return "--session is required: lowercase letters, digits and hyphens, at most 63 characters, and not a reserved name (owner, watcher, human, fleet, hub, and the like)"
	case !bus.ValidSwarm(crew):
		return "--crew is required: lowercase letters, digits and hyphens, at most 63 characters, and not duet or human"
	case !bus.ValidPrefix(prefix) || bus.ReservedPrefix(prefix):
		return "--prefix is required: a lowercase letter, then lowercase letters, digits and hyphens, ending in a letter or digit, at most 32 characters, and not a prefix that belongs to others (w, ob, th)"
	case role != string(bus.RoleMember) && role != string(bus.RoleLead):
		return "--role is required: member or lead"
	}
	return ""
}

// registryList is `registry list`: session, crew, prefix and role, tab-separated.
func (a admin) registryList(args []string) int {
	fs, path := a.flags()
	if code, stop := a.parse(fs, args); stop {
		return code
	}
	return a.withDB(dbPath(a.env, *path), true, func(d *db.DB) error {
		rows, err := d.ListRegistry()
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintln(a.stdout, "SESSION\tCREW\tPREFIX\tROLE")
		for _, r := range rows {
			_, _ = fmt.Fprintf(a.stdout, "%s\t%s\t%s\t%s\n", r.Session, r.Crew, r.Prefix, r.Role)
		}
		return nil
	})
}
