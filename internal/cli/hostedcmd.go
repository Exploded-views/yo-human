package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Exploded-views/yo-human/internal/busclient"
	"github.com/Exploded-views/yo-human/internal/problem"
)

// The hosted target: yo-human post, answers, item, reply and call talk to the hosted bus's MCP
// endpoint through internal/busclient. Each is one request, and prints the tool's result as one
// line of JSON on stdout. They are machine commands: there is no text form of the result.

const (
	postUsage    = `yo-human post --hosted --handle <h> [--kind <k>] [--severity <s>] [--urgency <u>] [--title <t>] [--summary <t>] [--detail <t> | --detail-file <path>] [--to <t>] [--required-action <t>] [--link <url>] [--repo <r>] [--ref <r>] [--action <a>: none unless the kind is approval]`
	answersUsage = `yo-human answers --hosted [--since <n>] [--wait <0..25 seconds>]`
	itemUsage    = `yo-human item --hosted <id>`
	replyUsage   = `yo-human reply --hosted --thread <id> --body <text> [--severity <s>] [--urgency <u>]`
	callUsage    = `yo-human call --hosted <tool> [--args-json <json object> | --args-file <path>]`

	// nodeEntry is the secrets-file entry that holds the node's bus credential (names are lower-case).
	nodeEntry = "yh-bus-token"
	// maxWait is the longest wait the bus accepts for answers, in seconds.
	maxWait = 25
	// retryNote is added to every failure that may leave a write committed.
	retryNote = "; a post may have committed, and a retry with the same --handle is safe"
)

// hostedTimeout is how long post, item, reply and call wait for the bus; answers adds its wait.
var hostedTimeout = 10 * time.Second

// timeoutFor is the request timeout for a call with these arguments: the base, plus the wait the
// call asks for (clamped to what the bus accepts), so a 25 second wait is not cut at 10.
func timeoutFor(args map[string]any) time.Duration {
	var n int64
	switch w := args["wait_seconds"].(type) {
	case int:
		n = int64(w)
	case json.Number:
		n, _ = w.Int64() // not a whole number: no extra time, and the bus refuses it
	}
	return hostedTimeout + time.Duration(min(max(n, 0), maxWait))*time.Second
}

// hostedCall is one validated tool call.
type hostedCall struct {
	tool string
	args map[string]any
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

// hostedRun parses the call, sends it and prints the result.
func (e *env) hostedRun(args []string, parse hostedParser) int {
	call, err := parse(e, args)
	if err != nil {
		return e.fail(err)
	}
	client, err := e.busClient(timeoutFor(call.args))
	if err != nil {
		return e.fail(err)
	}
	res, err := client.Call(context.Background(), call.tool, call.args)
	if err != nil {
		return e.fail(busProblem(err))
	}
	var line bytes.Buffer
	_ = json.Compact(&line, res) // the client returns only valid JSON
	_, _ = fmt.Fprintln(e.stdout, line.String())
	return ExitOK
}

// busClient builds the client: the url from YH_BUS_URL, else hosted.url (which the config accepts
// only from the system and user layers), and the token from YH_BUS_TOKEN, else the secrets file.
// Neither is ever printed.
func (e *env) busClient(timeout time.Duration) (*busclient.Client, error) {
	url := os.Getenv("YH_BUS_URL")
	if url == "" {
		cfg, err := e.load()
		if err != nil {
			return nil, err
		}
		url = cfg.Hosted.URL
	}
	if url == "" {
		return nil, problem.Configf("no bus url is set", "YH_BUS_URL in the environment, or hosted.url in your user config",
			"export YH_BUS_URL=https://<the bus's host>, or tell the human to set hosted.url in their user config")
	}
	token := os.Getenv("YH_BUS_TOKEN")
	if token == "" {
		vals, err := e.secretValues()
		if err != nil {
			return nil, err
		}
		token = vals[nodeEntry]
	}
	if token == "" {
		return nil, problem.Configf("no bus token is set", "YH_BUS_TOKEN in the environment, or a secret named "+nodeEntry,
			"export YH_BUS_TOKEN, or tell the human to store it with `yo-human secret set "+nodeEntry+"` in their own terminal (piped in on stdin)")
	}
	c, err := busclient.New(url, token, timeout)
	if err != nil {
		return nil, problem.Configf("the bus url is not usable: %s", "an https URL with a host and no user name (plain http only for a loopback bus)",
			"set YH_BUS_URL, or hosted.url in your user config, to the bus's https URL", strings.TrimPrefix(err.Error(), "busclient: "))
	}
	return c, nil
}

// busProblem maps a bus error to a problem, so an exit code and the shape of what is printed follow
// from the CLI's existing rules. The bus's `invalid` is a usage error (64) and `internal`, a
// protocol failure or a timeout are 70, which may have left a write committed. Every other code,
// one this CLI has never heard of included, is a refusal or an unreachable bus (69), printed by name.
func busProblem(err error) error {
	be := &busclient.Error{Code: busclient.CodeProtocol, What: "an error that is not the bus client's", Valid: "a *busclient.Error", Fix: "report this as a bug"}
	errors.As(err, &be)
	p := &problem.Problem{Kind: problem.Unavailable, What: "bus " + be.Code + ": " + be.What, Valid: be.Valid, Fix: be.Fix}
	switch be.Code {
	case "invalid":
		p.Kind = problem.Usage
	case "internal", busclient.CodeProtocol, busclient.CodeTimeout:
		p.Kind, p.Fix = problem.Internal, be.Fix+retryNote
	}
	return p
}

// hostedParse parses the flags of a hosted command. define adds the command's own flags. Up to
// want positional words are taken, and flags may come before or after them. A call without
// --hosted is refused: only the hosted target exists for these commands.
func (e *env) hostedParse(verb, valid string, args []string, want int, posWhat string, define func(*flag.FlagSet)) (*flag.FlagSet, []string, error) {
	fs := newFlags(verb)
	hosted := fs.Bool("hosted", false, "")
	define(fs)
	var pos []string
	for rest := args; ; {
		if err := fs.Parse(rest); errors.Is(err, flag.ErrHelp) {
			return nil, nil, errHelp
		} else if err != nil {
			return nil, nil, problem.Usagef("%s was given a flag it does not know, or a flag with no value (the text is not echoed)", valid,
				"check the spelling of each flag against the valid line", verb)
		}
		if fs.NArg() == 0 {
			break
		}
		pos, rest = append(pos, fs.Arg(0)), fs.Args()[1:]
	}
	if !*hosted {
		return nil, nil, problem.Usagef("only the hosted target exists for %s; pass --hosted", valid, "add --hosted: yo-human "+verb+" --hosted ...", verb)
	}
	if len(pos) != want {
		return nil, nil, problem.Usagef("%s", valid, "run it as the valid line shows", posWhat)
	}
	return fs, pos, nil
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
	fs, _, err := e.hostedParse("post", postUsage, args, 0, "post takes no arguments, only flags", func(fs *flag.FlagSet) {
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
	call := hostedCall{tool: "post", args: map[string]any{}}
	if err := optional(call.args, vals, postKeys); err != nil {
		return hostedCall{}, err
	}
	if _, given := call.args["action"]; !given && *vals["kind"] != "approval" {
		// The bus refuses a post with no action, and "none" is the one that every item but an approval
		// takes (an approval names what it authorizes, so it is left for the caller to say).
		call.args["action"] = "none"
	}
	set := setFlags(fs)
	if set["detail"] || set["detail-file"] {
		d, err := e.bodyOf(*detail, *detailFile, set["detail"], set["detail-file"])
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
	fs, _, err := e.hostedParse("answers", answersUsage, args, 0, "answers takes no arguments, only flags", func(fs *flag.FlagSet) {
		since, wait = fs.Int64("since", 0, ""), fs.Int("wait", 0, "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	set := setFlags(fs)
	call := hostedCall{tool: "answers", args: map[string]any{}}
	if set["since"] {
		if *since < 0 {
			return hostedCall{}, problem.Usagef("--since is negative", answersUsage, "pass the cursor a previous answers call printed as next, or 0")
		}
		call.args["since"] = *since
	}
	if set["wait"] {
		if *wait < 0 || *wait > maxWait {
			return hostedCall{}, problem.Usagef("--wait is %d seconds", "0 to 25 seconds", "pass a wait from 0 to 25", *wait)
		}
		call.args["wait_seconds"] = *wait
	}
	return call, nil
}

func (e *env) parseItem(args []string) (hostedCall, error) {
	_, pos, err := e.hostedParse("item", itemUsage, args, 1, "item takes one id", func(*flag.FlagSet) {})
	if err != nil {
		return hostedCall{}, err
	}
	if err := utf8Check("the id", pos[0]); err != nil {
		return hostedCall{}, err
	}
	return hostedCall{tool: "item", args: map[string]any{"id": pos[0]}}, nil
}

// replyKeys maps each reply flag to the bus's argument.
var replyKeys = map[string]string{"thread": "thread_id", "body": "body", "severity": "severity", "urgency": "urgency"}

func (e *env) parseReply(args []string) (hostedCall, error) {
	var vals map[string]*string
	_, _, err := e.hostedParse("reply", replyUsage, args, 0, "reply takes no arguments, only flags", func(fs *flag.FlagSet) {
		vals = stringFlags(fs, "thread", "body", "severity", "urgency")
	})
	if err != nil {
		return hostedCall{}, err
	}
	for _, need := range []string{"thread", "body"} {
		if *vals[need] == "" {
			return hostedCall{}, problem.Usagef("--%s is required", replyUsage, "name the thread (the item's id) with --thread and say something with --body", need)
		}
	}
	call := hostedCall{tool: "reply", args: map[string]any{}}
	if err := optional(call.args, vals, replyKeys); err != nil {
		return hostedCall{}, err
	}
	return call, nil
}

func (e *env) parseCall(args []string) (hostedCall, error) {
	var argsJSON, argsFile *string
	fs, pos, err := e.hostedParse("call", callUsage, args, 1, "call takes one tool name", func(fs *flag.FlagSet) {
		argsJSON, argsFile = fs.String("args-json", "", ""), fs.String("args-file", "", "")
	})
	if err != nil {
		return hostedCall{}, err
	}
	if err := utf8Check("the tool name", pos[0]); err != nil {
		return hostedCall{}, err
	}
	set := setFlags(fs)
	call := hostedCall{tool: pos[0], args: map[string]any{}}
	if set["args-json"] || set["args-file"] {
		raw, err := e.bodyOf(*argsJSON, *argsFile, set["args-json"], set["args-file"])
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
