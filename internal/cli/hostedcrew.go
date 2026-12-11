package cli

import (
	"flag"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/Exploded-views/yo-human/internal/problem"
)

// The crew commands: send, inbox and thread reach the hosted bus's crew message tools (the bus must
// run with YH_CREW_TOOLS=on). They are built like the other hosted verbs. A flag is named for the
// tool's argument (snake_case becomes kebab-case), and a flag that is absent sends no argument. The
// bus validates the kinds, ids and fields, and names the one it refuses in `invalid`.

const (
	sendUsage   = `yo-human send --hosted --kind <k> [--as <session>] [--id <id>] [--rev <n>] [--to <s>] [--scope <s>] [--needs <owner|none>] [--class <D|G>] [--due <t>] [--eta <t>] [--re <id@rev>] [--dep <list>] [--sup <id@rev>] [--model <m>] [--by <s>] [--via <s>] [--body <text> | --body-file <path>] [--detail <text> | --detail-file <path>]` + timeoutUsage
	inboxUsage  = `yo-human inbox --hosted [--as <session>] [--since <n>] [--ack <n>] [--wait <0..25 seconds>] [--kinds <k1,k2>] [--scope <s>]` + timeoutUsage
	threadUsage = `yo-human thread --hosted (--id <id> | --scope <s>)` + timeoutUsage

	// sessionEnv names the session when --as is not given.
	sessionEnv = "YH_BUS_SESSION"
)

// crewSendKeys maps each send flag that takes a string to the tool's argument; the body and the
// detail have their own rules.
var crewSendKeys = map[string]string{
	"kind": "kind", "id": "id", "to": "to", "scope": "scope", "needs": "needs", "class": "class", "due": "due", "eta": "eta",
	"re": "re", "dep": "dep", "sup": "sup", "model": "model", "by": "by", "via": "via",
}

func cmdSend(e *env, args []string) int   { return e.hostedRun(args, (*env).parseSend) }
func cmdInbox(e *env, args []string) int  { return e.hostedRun(args, (*env).parseInbox) }
func cmdThread(e *env, args []string) int { return e.hostedRun(args, (*env).parseThread) }

// sessionOf is the session a crew call speaks as: --as, else YH_BUS_SESSION, else none (empty),
// and then the call names no writer or reader and the bus decides: a session token already names
// the session. It is a name, not a secret, so it is printed freely.
func sessionOf(as string, asSet bool) (string, error) {
	from := "--as"
	if asSet && as == "" {
		return "", problem.Usagef("--as is empty", "a registered session name",
			"name the session, or leave --as out to use "+sessionEnv)
	}
	if as == "" {
		as, from = os.Getenv(sessionEnv), sessionEnv
	}
	return as, utf8Check(from, as)
}

// withSession sets args[key] to session when one was named.
func withSession(args map[string]any, key, session string) map[string]any {
	if session != "" {
		args[key] = session
	}
	return args
}

// textArg adds the body or detail to args when one of its flags was given and says something.
func (e *env) textArg(args map[string]any, set map[string]bool, key string, f textFlag,
	text, file *string) error {
	if !set[key] && !set[key+"-file"] {
		return nil
	}
	v, err := e.bodyFrom(*text, *file, f, set[key], set[key+"-file"])
	if err != nil {
		return err
	}
	if v != "" {
		args[key] = v
	}
	return nil
}

func (e *env) parseSend(args []string) (hostedCall, error) {
	var vals map[string]*string
	var as, body, bodyFile, detail, detailFile *string
	var rev *int64
	hp, err := e.hostedParse("send", sendUsage, args, 0, "send takes no arguments, only flags", func(fs *flag.FlagSet) {
		vals = stringFlags(fs, slices.Collect(maps.Keys(crewSendKeys))...)
		as, rev = fs.String("as", "", ""), fs.Int64("rev", 0, "")
		body, bodyFile = fs.String("body", "", ""), fs.String("body-file", "", "")
		detail, detailFile = fs.String("detail", "", ""), fs.String("detail-file", "", "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	set := setFlags(hp.fs)
	session, err := sessionOf(*as, set["as"])
	if err != nil {
		return hostedCall{}, err
	}
	call := hostedCall{tool: "send", args: withSession(map[string]any{}, "writer", session), base: hp.timeout, sessionFlags: true}
	if err := optional(call.args, vals, crewSendKeys); err != nil {
		return hostedCall{}, err
	}
	if set["rev"] {
		call.args["rev"] = *rev
	}
	if err := e.textArg(call.args, set, "body", bodyFlag, body, bodyFile); err != nil {
		return hostedCall{}, err
	}
	return call, e.textArg(call.args, set, "detail", detailFlag, detail, detailFile)
}

func (e *env) parseInbox(args []string) (hostedCall, error) {
	var as, kinds, scope *string
	var since, ack *int64
	var wait *int
	hp, err := e.hostedParse("inbox", inboxUsage, args, 0, "inbox takes no arguments, only flags", func(fs *flag.FlagSet) {
		as, kinds, scope = fs.String("as", "", ""), fs.String("kinds", "", ""), fs.String("scope", "", "")
		since, ack, wait = fs.Int64("since", 0, ""), fs.Int64("ack", 0, ""), fs.Int("wait", 0, "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	set := setFlags(hp.fs)
	session, err := sessionOf(*as, set["as"])
	if err != nil {
		return hostedCall{}, err
	}
	call := hostedCall{tool: "inbox", args: withSession(map[string]any{}, "reader", session), base: hp.timeout, sessionFlags: true}
	if err := optional(call.args, map[string]*string{"scope": scope}, map[string]string{"scope": "scope"}); err != nil {
		return hostedCall{}, err
	}
	if err := kindsArg(call.args, *kinds); err != nil {
		return hostedCall{}, err
	}
	for name, n := range map[string]*int64{"since": since, "ack": ack} {
		if set[name] {
			call.args[name] = *n
		}
	}
	return call, waitArg(call.args, set["wait"], *wait)
}

// kindsArg adds a --kinds list to args, each kind trimmed. An empty kind is refused.
func kindsArg(args map[string]any, kinds string) error {
	if err := utf8Check("--kinds", kinds); err != nil {
		return err
	}
	if kinds == "" {
		return nil
	}
	list := strings.Split(kinds, ",")
	for i, k := range list {
		list[i] = strings.TrimSpace(k)
		if list[i] == "" {
			return problem.Usagef("--kinds has an empty kind",
				"a comma-separated list of kinds, such as task,ask", "remove the extra comma or space")
		}
	}
	args["kinds"] = list
	return nil
}

// waitArg adds a --wait that was given (answers and inbox have one) to args as wait_seconds, if it
// is within what the bus accepts.
func waitArg(args map[string]any, given bool, wait int) error {
	if !given {
		return nil
	}
	if wait < 0 || wait > maxWait {
		return problem.Usagef("--wait is %d seconds", "0 to 25 seconds", "pass a wait from 0 to 25", wait)
	}
	args["wait_seconds"] = wait
	return nil
}

func (e *env) parseThread(args []string) (hostedCall, error) {
	var vals map[string]*string
	hp, err := e.hostedParse("thread", threadUsage, args, 0, "thread takes no arguments, only flags", func(fs *flag.FlagSet) {
		vals = stringFlags(fs, "id", "scope")
	})
	if err != nil {
		return hostedCall{}, err
	}
	call := hostedCall{tool: "thread", args: map[string]any{}, base: hp.timeout}
	if err := optional(call.args, vals, map[string]string{"id": "id", "scope": "scope"}); err != nil {
		return hostedCall{}, err
	}
	if len(call.args) != 1 {
		return hostedCall{}, problem.Usagef("thread takes exactly one of --id and --scope", threadUsage, "name a thread by its root's --id, or list the roots of a --scope, not both")
	}
	return call, nil
}
