package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"

	"github.com/Exploded-views/yo-human/internal/channel"
	"github.com/Exploded-views/yo-human/internal/config"
	"github.com/Exploded-views/yo-human/internal/mcpstdio"
	"github.com/Exploded-views/yo-human/internal/problem"
	"github.com/Exploded-views/yo-human/internal/version"
)

// mcpInstructions are sent in initialize: how a model should use the tools.
const mcpInstructions = "yo-human reaches your human. Your own rules decide whether the human " +
	"is needed and how loud; this server only makes the call. Read `levels` first and choose " +
	"a level by its use_when; never guess a level name and never send a test message to " +
	"learn the tools. A result with exit 75 is queued, not delivered: the message is safe " +
	"and the result's next field says what to do. Never put a secret in a message. The " +
	"resource " + mcpSkillURI + " says how to use these tools well."

// mcpUnreadable is the level part of the notify description when the config cannot be read.
const mcpUnreadable = "The config could not be read; call levels to see the problem."

// mcpBuild maps a tool's arguments to the CLI command line that runs it.
type mcpBuild func(json.RawMessage) ([]string, error)

// mcpBuilders are the tools by name. tools/call looks a tool up here, so a call does not rebuild
// the tool list (and with it the notify description, which loads the config).
var mcpBuilders = map[string]mcpBuild{
	"notify":  notifyArgv,
	"levels":  levelsArgv,
	"resolve": resolveArgv,
	"status":  statusArgv,
}

// init registers the verb here, not in the commands literal: cmdMCP runs the CLI in process
// through run, and run reads commands, so a literal entry would be an initialization cycle. init
// runs before any call, so the usage, the help and the unknown-command list all see it.
func init() { commands["mcp"] = cmdMCP }

// cmdMCP serves the MCP tools on stdin and stdout until EOF. The client starts it and it ends
// with the client. Everything it prints on failure goes to stderr: stdout carries only the
// protocol. --config is refused: each tool call runs the CLI afresh, which reads the config
// layers from the environment, so only YO_HUMAN_CONFIG can name a file.
func cmdMCP(e *env, args []string) int {
	if len(args) > 0 {
		return e.fail(usageErr("mcp"))
	}
	if e.configFile != "" {
		return e.fail(problem.Usagef("mcp does not take --config",
			"YO_HUMAN_CONFIG=<file> in the server's environment",
			"drop --config from the server's args and set YO_HUMAN_CONFIG instead"))
	}
	server := mcpstdio.Server{
		Name:         "yo-human",
		Version:      version.Release(),
		Instructions: mcpInstructions,
		Tools:        mcpTools,
		Call:         mcpCall,
		Resources:    mcpResources(),
	}
	err := mcpstdio.Serve(context.Background(), e.stdin, e.stdout, server)
	if err == nil {
		return ExitOK
	}
	p := problem.Internalf("the MCP server stopped: %s", "an MCP client on stdin and stdout",
		"start `yo-human mcp` again", err.Error())
	return writeFailure(e.stderr, []*problem.Problem{p}, false, nil, nil)
}

// mcpCall runs the named tool, without listing the tools first.
func mcpCall(_ context.Context, name string, raw json.RawMessage) (mcpstdio.Result, bool) {
	build, ok := mcpBuilders[name]
	if !ok {
		return mcpstdio.Result{}, false
	}
	return runTool(raw, build), true
}

// mcpTools builds the four tools afresh, so the notify description follows the config.
func mcpTools() []mcpstdio.Tool {
	return []mcpstdio.Tool{
		{
			Name:        "notify",
			Description: notifyDescription(),
			InputSchema: notifySchema(),
			Annotations: mcpstdio.Annotations{OpenWorld: true},
			Call:        callWith(notifyArgv),
		},
		{
			Name: "levels",
			Description: "List the human's levels with use_when, ask and quiet-hours rules, " +
				"and where each sends. Like every yo-human command it first sends any " +
				"queued messages that are due.",
			InputSchema: objectSchema(map[string]any{}, nil),
			Annotations: mcpstdio.Annotations{OpenWorld: true},
			Call:        callWith(levelsArgv),
		},
		{
			Name: "resolve",
			Description: "Close an incident you opened with dedup_key, so its reminders stop; " +
				"note says what fixed it.",
			InputSchema: resolveSchema(),
			Annotations: mcpstdio.Annotations{Idempotent: true, OpenWorld: true},
			Call:        callWith(resolveArgv),
		},
		{
			Name: "status",
			Description: "Show queued and open messages for this project (or all with " +
				"all: true). It first sends any queued messages that are due.",
			InputSchema: statusSchema(),
			Annotations: mcpstdio.Annotations{OpenWorld: true},
			Call:        callWith(statusArgv),
		},
	}
}

// callWith is a tool's Call: it runs the CLI command that build maps the arguments to.
func callWith(build mcpBuild) func(context.Context, json.RawMessage) mcpstdio.Result {
	return func(_ context.Context, raw json.RawMessage) mcpstdio.Result {
		return runTool(raw, build)
	}
}

// notifyDescription is the notify tool's description, with one line per configured level. It
// loads the config layers, which opens the state directory for the project-file trust lookup; it
// never flushes the queue and never reads a secret.
func notifyDescription() string {
	lead := "Send a message to your human at one of their levels. The levels:\n"
	tail := "\nExit codes in the result: 0 delivered; 75 queued, so follow next; " +
		"64, 69 and 78 refused, so read error.fix."
	return lead + strings.Join(levelLines(), "\n") + tail
}

// levelLines describes each level as `name (ask ..., quiet hours ...): use_when`.
func levelLines() []string {
	e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
	defer func() {
		for _, f := range e.cleanup {
			f()
		}
	}()
	cfg, err := e.load()
	if err != nil {
		return []string{mcpUnreadable}
	}
	lines := make([]string, 0, len(cfg.Levels))
	for _, l := range cfg.Levels {
		lines = append(lines, levelLine(l))
	}
	return lines
}

// levelLine is one level's line in the notify description.
func levelLine(l config.Level) string {
	ask, quiet, extra := "optional", "send", ""
	if l.AskRequired {
		ask = "required"
	}
	if l.HoldInQuietHours {
		quiet = "hold"
	}
	if l.Confirm {
		extra = ", needs confirm"
	}
	line := l.Name + " (ask " + ask + ", quiet hours " + quiet + extra + "): " + oneLine(l.UseWhen)
	if canWake(l) {
		line += " (can wake the human)"
	}
	return line
}

// canWake reports whether a level sends at an interruption that wakes someone.
func canWake(l config.Level) bool {
	for _, s := range l.Send {
		if s.Interruption == channel.Critical || s.Interruption == channel.TimeSensitive {
			return true
		}
	}
	return false
}

// strProp is a string property of an input schema.
func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

// objectSchema is an input schema that refuses fields it does not list.
func objectSchema(props map[string]any, required []string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func notifySchema() map[string]any {
	return objectSchema(map[string]any{
		"level":     strProp("The level name, from levels."),
		"title":     strProp("One-line summary of what the human needs to know."),
		"body":      strProp("More detail. Newlines are kept. The value - is refused."),
		"ask":       strProp("The question for the human, when the level needs one."),
		"link":      strProp("A URL with more context."),
		"dedup_key": strProp("A stable key; one key is one incident, and resolve closes it."),
		"project":   strProp("The project this is about, when it is not the current one."),
		"agent":     strProp("Your name, so the human knows who is asking."),
		"confirm":   strProp("Repeat the level name when the level needs confirmation."),
	}, []string{"level", "title"})
}

func resolveSchema() map[string]any {
	return objectSchema(map[string]any{
		"dedup_key": strProp("The key the incident was opened with."),
		"note":      strProp("What fixed it."),
		"project":   strProp("The incident's project, when it is not the current one."),
	}, []string{"dedup_key"})
}

func statusSchema() map[string]any {
	return objectSchema(map[string]any{
		"project": strProp("Show this project instead of the current one."),
		"all":     map[string]any{"type": "boolean", "description": "Show every project."},
	}, nil)
}

// notifyIn, resolveIn and statusIn are the arguments each tool accepts. Pointers tell a field
// that was sent from one that was not.
type notifyIn struct {
	Level    *string `json:"level"`
	Title    *string `json:"title"`
	Body     *string `json:"body"`
	Ask      *string `json:"ask"`
	Link     *string `json:"link"`
	DedupKey *string `json:"dedup_key"`
	Project  *string `json:"project"`
	Agent    *string `json:"agent"`
	Confirm  *string `json:"confirm"`
}

type resolveIn struct {
	DedupKey *string `json:"dedup_key"`
	Note     *string `json:"note"`
	Project  *string `json:"project"`
}

type statusIn struct {
	Project *string `json:"project"`
	All     *bool   `json:"all"`
}

// strFlag is one optional string flag of a command.
type strFlag struct {
	name string
	val  *string
}

// argvOf is the command line for a verb: --json, then --name=value for each flag that was sent.
// Only the one-argument form is used, so a value that starts with -- can never become a flag.
func argvOf(verb string, flags ...strFlag) []string {
	out := []string{verb, "--json"}
	for _, f := range flags {
		if f.val != nil {
			out = append(out, "--"+f.name+"="+*f.val)
		}
	}
	return out
}

// decodeArgs reads the arguments object into v, refusing unknown fields and wrong types. An
// absent or null value counts as an empty object.
func decodeArgs(raw json.RawMessage, v any) error {
	if len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null" {
		raw = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		reason := "the arguments are not an object of the right types"
		if strings.HasPrefix(err.Error(), "json: unknown field") {
			reason = "an unknown field was sent"
		}
		return problem.Usagef("the arguments are not valid: %s",
			"a JSON object with the fields in the tool's input schema",
			"send only the schema's fields, with their types", reason)
	}
	return nil
}

func notifyArgv(raw json.RawMessage) ([]string, error) {
	var a notifyIn
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	if a.Body != nil && *a.Body == "-" {
		return nil, problem.Usagef(`body "-" means stdin in the CLI; MCP has no stdin`,
			"the body text itself", "send the text in body")
	}
	return argvOf("notify",
		strFlag{"level", a.Level}, strFlag{"title", a.Title}, strFlag{"body", a.Body},
		strFlag{"ask", a.Ask}, strFlag{"link", a.Link}, strFlag{"dedup-key", a.DedupKey},
		strFlag{"project", a.Project}, strFlag{"agent", a.Agent},
		strFlag{"confirm", a.Confirm}), nil
}

func levelsArgv(raw json.RawMessage) ([]string, error) {
	var a struct{}
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	return []string{"levels", "--json", "--sends"}, nil
}

func resolveArgv(raw json.RawMessage) ([]string, error) {
	var a resolveIn
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	return argvOf("resolve", strFlag{"dedup-key", a.DedupKey}, strFlag{"note", a.Note},
		strFlag{"project", a.Project}), nil
}

func statusArgv(raw json.RawMessage) ([]string, error) {
	var a statusIn
	if err := decodeArgs(raw, &a); err != nil {
		return nil, err
	}
	argv := argvOf("status", strFlag{"project", a.Project})
	if a.All != nil && *a.All {
		argv = append(argv, "--all")
	}
	return argv, nil
}

// runTool builds the command line, runs the CLI itself in this process with an empty stdin, and
// maps what it printed to a tool result.
func runTool(raw json.RawMessage, build mcpBuild) mcpstdio.Result {
	argv, err := build(raw)
	if err != nil {
		return failureResult(err)
	}
	var out, errb bytes.Buffer
	code := run(argv, strings.NewReader(""), &out, &errb)
	return resultOf(out.Bytes(), code)
}

// failureResult is a refused call, in the same JSON shape the CLI prints for a failure.
func failureResult(err error) mcpstdio.Result {
	var buf bytes.Buffer
	code := writeFailure(&buf, flatten(err), true, nil, nil)
	return resultOf(buf.Bytes(), code)
}

// resultOf maps the CLI's JSON object and exit code to a tool result: the object plus "exit".
// Exit 75 (queued) is not an error. A run that printed no JSON is an internal error.
func resultOf(out []byte, code int) mcpstdio.Result {
	var obj map[string]any
	if err := json.Unmarshal(out, &obj); err != nil || len(obj) == 0 {
		return internalResult()
	}
	obj["exit"] = code
	text, _ := json.Marshal(obj) // the object came from JSON, so it marshals
	isError := code != ExitOK && code != ExitQueued
	return mcpstdio.Result{Structured: obj, Text: string(text), IsError: isError}
}

// internalResult is the result for a CLI run that printed no JSON object.
func internalResult() mcpstdio.Result {
	// writeFailure always prints a valid JSON object, so failureResult cannot loop back here.
	return failureResult(problem.Internalf("the CLI printed no JSON result",
		"one JSON object on stdout", "report this as a bug"))
}
