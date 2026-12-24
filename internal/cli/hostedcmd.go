package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/Exploded-views/yo-human/internal/problem"
)

// The hosted target: yo-human post, answers, item, reply, call and the crew verbs send, inbox and
// thread (hostedcrew.go) talk to the hosted bus's MCP endpoint through internal/busclient. Each is
// one request, and prints the tool's result as one line of JSON on stdout. They are machine
// commands: there is no text form of the result.

const (
	timeoutUsage = ` [--timeout <1s..60s>]`
	postUsage    = `yo-human post --hosted --handle <h> [--kind <k>] [--severity <s>] [--urgency <u>] [--title <t>] [--summary <t>] [--detail <t> | --detail-file <path>] [--to <t>] [--required-action <t>] [--link <url>] [--repo <r>] [--ref <r>] [--action <a>: none unless the kind is approval]` + timeoutUsage
	answersUsage = `yo-human answers --hosted [--since <n>] [--wait <0..25 seconds>]` + timeoutUsage
	itemUsage    = `yo-human item --hosted <id>` + timeoutUsage
	replyUsage   = `yo-human reply --hosted --thread <id> (--body <text> | --body-file <path>) [--severity <s>] [--urgency <u>]` + timeoutUsage
	callUsage    = `yo-human call --hosted <tool> [--args-json <json object> | --args-file <path>]` + timeoutUsage

	// maxWait is the longest wait the bus accepts for answers and inbox, in seconds.
	maxWait = 25
	// minTimeout and maxTimeout bound --timeout (before the answers or inbox wait is added).
	minTimeout = time.Second
	maxTimeout = time.Minute
)

// hostedTimeout is how long post, item, reply, call, send and thread wait for the bus when
// --timeout is not given; answers and inbox add their wait. It stays inside the 10 second timeout
// of a Claude Code hook.
var hostedTimeout = 8 * time.Second

// timeoutFor is the request timeout for a call with these arguments: the base, plus the wait the
// call asks for (clamped to what the bus accepts), so a 25 second wait is not cut at the base.
func timeoutFor(base time.Duration, args map[string]any) time.Duration {
	var n int64
	switch w := args["wait_seconds"].(type) {
	case int:
		n = int64(w)
	case json.Number:
		n, _ = w.Int64() // not a whole number: no extra time, and the bus refuses it
	}
	return base + time.Duration(min(max(n, 0), maxWait))*time.Second
}

// hostedCall is one validated tool call and the timeout it runs under, before its wait.
type hostedCall struct {
	tool string
	args map[string]any
	base time.Duration
	// sessionFlags is set for send and inbox, the verbs that read --as and YH_BUS_SESSION.
	sessionFlags bool
}

type hostedParser func(e *env, args []string) (hostedCall, error)

func cmdPost(e *env, args []string) int {
	return e.hostedRun(args, (*env).parsePost)
}

func cmdAnswers(e *env, args []string) int {
	return e.hostedRun(args, (*env).parseAnswers)
}

func cmdItem(e *env, args []string) int {
	return e.hostedRun(args, (*env).parseItem)
}

func cmdReply(e *env, args []string) int {
	return e.hostedRun(args, (*env).parseReply)
}

func cmdCall(e *env, args []string) int {
	return e.hostedRun(args, (*env).parseCall)
}

// hostedRun parses the call, sends it and prints the result, scrubbed of the token.
func (e *env) hostedRun(args []string, parse hostedParser) int {
	call, err := parse(e, args)
	if err != nil {
		return e.fail(err)
	}
	client, token, err := e.busClient(timeoutFor(call.base, call.args))
	if err != nil {
		return e.fail(err)
	}
	res, err := client.Call(context.Background(), call.tool, call.args)
	if err != nil {
		return e.fail(busProblem(err, call, token))
	}
	var line bytes.Buffer
	_ = json.Compact(&line, res) // the client returns only valid JSON
	_, _ = fmt.Fprintln(e.stdout, scrub(line.String(), token))
	return ExitOK
}

// hostedFlags is what hostedParse found: the flags, the positional words and --timeout.
type hostedFlags struct {
	fs      *flag.FlagSet
	pos     []string
	timeout time.Duration
}

// hostedParse parses the flags of a hosted command. define adds the command's own flags. Up to
// want positional words are taken, and flags may come before or after them. A call without
// --hosted is refused: only the hosted target exists for these commands.
func (e *env) hostedParse(verb, valid string, args []string, want int, posWhat string, define func(*flag.FlagSet)) (*hostedFlags, error) {
	fs := newFlags(verb)
	hosted := fs.Bool("hosted", false, "")
	timeoutText := fs.String("timeout", "", "")
	define(fs)
	var pos []string
	for rest := args; ; {
		if err := fs.Parse(rest); errors.Is(err, flag.ErrHelp) {
			return nil, errHelp
		} else if err != nil {
			return nil, problem.Usagef("%s was given a flag it does not know, or a flag with no value (the text is not echoed)", valid,
				"check the spelling of each flag against the valid line", verb)
		}
		if fs.NArg() == 0 {
			break
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	switch {
	case !*hosted:
		return nil, problem.Usagef("only the hosted target exists for %s; pass --hosted", valid, "add --hosted: yo-human "+verb+" --hosted ...", verb)
	case len(pos) != want:
		return nil, problem.Usagef("%s", valid, "run it as the valid line shows", posWhat)
	}
	timeout, err := timeoutOf(valid, *timeoutText, setFlags(fs)["timeout"])
	if err != nil {
		return nil, err
	}
	return &hostedFlags{fs: fs, pos: pos, timeout: timeout}, nil
}

// timeoutOf is the request timeout: hostedTimeout unless --timeout was given, which needs a unit
// (a bare number is refused) and must lie within 1s to 60s.
func timeoutOf(valid, text string, given bool) (time.Duration, error) {
	if !given {
		return hostedTimeout, nil
	}
	d, err := time.ParseDuration(text)
	switch {
	case err != nil:
		return 0, problem.Usagef("--timeout needs a duration with a unit, from 1s to 60s, such as 8s or 1m", valid, "write the unit: --timeout 8s")
	case d < minTimeout || d > maxTimeout:
		return 0, problem.Usagef("--timeout is outside 1s to 60s", valid, "pass --timeout between 1s and 60s; in a hook, set it below the hook's own timeout")
	}
	return d, nil
}

// optional adds each non-empty value to args under its key, refusing text that is not UTF-8.
func optional(args map[string]any, vals map[string]*string, keys map[string]string) error {
	for flagName, key := range keys {
		v := *vals[flagName]
		if err := utf8Check("--"+flagName, v); err != nil {
			return err
		}
		if v != "" {
			args[key] = v
		}
	}
	return nil
}

// stringFlags registers each named string flag and returns its value by name.
func stringFlags(fs *flag.FlagSet, names ...string) map[string]*string {
	vals := map[string]*string{}
	for _, n := range names {
		vals[n] = fs.String(n, "", "")
	}
	return vals
}

// postKeys maps each post flag to the bus's field: the Draft's name, with _ for -.
var postKeys = map[string]string{
	"handle": "handle", "kind": "kind", "severity": "severity", "urgency": "urgency", "title": "title", "summary": "summary",
	"to": "to", "required-action": "required_action", "link": "link", "repo": "repo", "ref": "ref", "action": "action",
}

func (e *env) parsePost(args []string) (hostedCall, error) {
	var vals map[string]*string
	var detail, detailFile *string
	hp, err := e.hostedParse("post", postUsage, args, 0, "post takes no arguments, only flags", func(fs *flag.FlagSet) {
		vals = stringFlags(fs, "handle", "kind", "severity", "urgency", "title", "summary", "to", "required-action", "link", "repo", "ref", "action")
		detail, detailFile = fs.String("detail", "", ""), fs.String("detail-file", "", "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	if *vals["handle"] == "" {
		return hostedCall{}, problem.Usagef("--handle is required", postUsage,
			"name the item with --handle <name>: a retry after a timeout with the same handle is safe, and one without is not")
	}
	call := hostedCall{tool: "post", args: map[string]any{}, base: hp.timeout}
	if err := optional(call.args, vals, postKeys); err != nil {
		return hostedCall{}, err
	}
	if _, given := call.args["action"]; !given && *vals["kind"] != "approval" {
		// The bus refuses a post with no action, and "none" is the one that every item but an approval
		// takes (an approval names what it authorizes, so it is left for the caller to say).
		call.args["action"] = "none"
	}
	set := setFlags(hp.fs)
	if set["detail"] || set["detail-file"] {
		d, err := e.bodyFrom(*detail, *detailFile, detailFlag, set["detail"], set["detail-file"])
		if err != nil {
			return hostedCall{}, err
		}
		if d != "" {
			call.args["detail"] = d
		}
	}
	return call, nil
}

func (e *env) parseAnswers(args []string) (hostedCall, error) {
	var since *int64
	var wait *int
	hp, err := e.hostedParse("answers", answersUsage, args, 0, "answers takes no arguments, only flags", func(fs *flag.FlagSet) {
		since, wait = fs.Int64("since", 0, ""), fs.Int("wait", 0, "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	set := setFlags(hp.fs)
	call := hostedCall{tool: "answers", args: map[string]any{}, base: hp.timeout}
	if set["since"] {
		if *since < 0 {
			return hostedCall{}, problem.Usagef("--since is negative", answersUsage, "pass the cursor a previous answers call printed as next, or 0")
		}
		call.args["since"] = *since
	}
	return call, waitArg(call.args, set["wait"], *wait)
}

func (e *env) parseItem(args []string) (hostedCall, error) {
	hp, err := e.hostedParse("item", itemUsage, args, 1, "item takes one id", func(*flag.FlagSet) {})
	if err != nil {
		return hostedCall{}, err
	}
	if err := utf8Check("the id", hp.pos[0]); err != nil {
		return hostedCall{}, err
	}
	return hostedCall{tool: "item", args: map[string]any{"id": hp.pos[0]}, base: hp.timeout}, nil
}

// replyKeys maps each reply flag to the bus's argument; the body has its own rules.
var replyKeys = map[string]string{"thread": "thread_id", "severity": "severity", "urgency": "urgency"}

func (e *env) parseReply(args []string) (hostedCall, error) {
	var vals map[string]*string
	var body, bodyFile *string
	hp, err := e.hostedParse("reply", replyUsage, args, 0, "reply takes no arguments, only flags", func(fs *flag.FlagSet) {
		vals = stringFlags(fs, "thread", "severity", "urgency")
		body, bodyFile = fs.String("body", "", ""), fs.String("body-file", "", "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	set := setFlags(hp.fs)
	text, err := e.bodyFrom(*body, *bodyFile, bodyFlag, set["body"], set["body-file"])
	if err != nil {
		return hostedCall{}, err
	}
	for need, got := range map[string]string{"thread": *vals["thread"], "body": text} {
		if got == "" {
			return hostedCall{}, problem.Usagef("--%s is required", replyUsage, "name the thread (the item's id) with --thread and say something with --body", need)
		}
	}
	call := hostedCall{tool: "reply", args: map[string]any{"body": text}, base: hp.timeout}
	if err := optional(call.args, vals, replyKeys); err != nil {
		return hostedCall{}, err
	}
	return call, nil
}

func (e *env) parseCall(args []string) (hostedCall, error) {
	var argsJSON, argsFile *string
	hp, err := e.hostedParse("call", callUsage, args, 1, "call takes one tool name", func(fs *flag.FlagSet) {
		argsJSON, argsFile = fs.String("args-json", "", ""), fs.String("args-file", "", "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	if err := utf8Check("the tool name", hp.pos[0]); err != nil {
		return hostedCall{}, err
	}
	set := setFlags(hp.fs)
	call := hostedCall{tool: hp.pos[0], args: map[string]any{}, base: hp.timeout}
	if set["args-json"] || set["args-file"] {
		raw, err := e.bodyFrom(*argsJSON, *argsFile, argsFlag, set["args-json"], set["args-file"])
		if err != nil {
			return hostedCall{}, err
		}
		if call.args, err = jsonObject(raw); err != nil {
			return hostedCall{}, err
		}
	}
	return call, nil
}

// jsonObject decodes raw, which must be exactly one JSON object. Numbers keep their text, so a
// large integer is sent as it was written. The text is never echoed: it may hold a secret.
func jsonObject(raw string) (map[string]any, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "{") || !json.Valid([]byte(raw)) {
		return nil, problem.Usagef("the call's arguments are not a JSON object (the text is not echoed)", `one JSON object, such as '{"since":0}'`,
			"pass a JSON object with --args-json, or put it in a file for --args-file")
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var m map[string]any
	_ = dec.Decode(&m) // valid, and it opens with a brace: an object
	return m, nil
}
