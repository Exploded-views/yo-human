package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Exploded-views/yo-human/internal/busclient"
	"github.com/Exploded-views/yo-human/internal/problem"
)

const (
	// nodeEntry is the secrets-file entry that holds the node's bus credential (names are lower-case).
	nodeEntry = "yh-bus-token"
	// retryNote is added to a post's failure that may have left it committed (see retryNoteFor).
	retryNote = "; a post may have committed, and a retry with the same --handle is safe"
	// sendNote is a send's, with the fields that name the message filled in.
	sendNote = "; a send may have been stored; a retry with the same %s and the same content is safe (unchanged)"
	// replyNote is a reply's: it is not idempotent, so a blind retry may store it twice.
	replyNote = "; a reply may have been stored, and a retry may store it twice: " +
		"read the thread (yo-human item --hosted <id>) before retrying"
	// callNote is for any other tool reached through call, whose writes the CLI does not know.
	callNote = "; the call may have committed a write: check before retrying"
	// scrubbed stands where a bus's own text echoed the credential.
	scrubbed = "[redacted]"
)

// busClient builds the client and returns the credential it holds, so what the bus says back can be
// scrubbed of it. The url and the token are paired by where they come from: the url from YH_BUS_URL
// takes only a token from YH_BUS_TOKEN, and the url from hosted.url (which the config accepts only
// from the system and user layers) takes YH_BUS_TOKEN, else the stored token. A process that can
// run yo-human can set the environment, so it must not be able to aim the stored token elsewhere.
// Neither is ever printed.
func (e *env) busClient(timeout time.Duration) (*busclient.Client, string, error) {
	url, token := os.Getenv("YH_BUS_URL"), os.Getenv("YH_BUS_TOKEN")
	if url != "" && token == "" {
		return nil, "", problem.Configf("YH_BUS_URL needs YH_BUS_TOKEN: the stored token goes only to hosted.url from your system or user config",
			"YH_BUS_URL and YH_BUS_TOKEN both in the environment, or neither, with hosted.url in your system or user config and the "+nodeEntry+" secret",
			"export YH_BUS_TOKEN as well, or unset YH_BUS_URL")
	}
	if url == "" {
		cfg, err := e.load()
		if err != nil {
			return nil, "", err
		}
		url = cfg.Hosted.URL
	}
	if url == "" {
		return nil, "", problem.Configf("no bus url is set", "YH_BUS_URL in the environment, or hosted.url in your system or user config",
			"export YH_BUS_URL=https://<the bus's host> with YH_BUS_TOKEN, or tell the human to set hosted.url in their system or user config")
	}
	if token == "" {
		vals, err := e.secretValues()
		if err != nil {
			return nil, "", err
		}
		token = vals[nodeEntry]
	}
	if token == "" {
		return nil, "", problem.Configf("no bus token is set", "YH_BUS_TOKEN in the environment, or a secret named "+nodeEntry,
			"export YH_BUS_TOKEN, or tell the human to store it with `yo-human secret set "+nodeEntry+"` in their own terminal (piped in on stdin)")
	}
	c, err := busclient.New(url, token, timeout)
	if err != nil {
		return nil, "", problem.Configf("the bus url is not usable: %s", "an https URL with a host and no user name (plain http only for a loopback bus)",
			"set YH_BUS_URL, or hosted.url in your system or user config, to the bus's https URL", strings.TrimPrefix(err.Error(), "busclient: "))
	}
	return c, token, nil
}

// busProblem maps a bus error to a problem, so an exit code and the shape of what is printed follow
// from the CLI's existing rules. The bus's `invalid` is a usage error (64) and `internal`, a
// protocol failure or a timeout are 70, which may have left a write committed. Every other code,
// one this CLI has never heard of included, is a refusal or an unreachable bus (69), printed by
// name. A refused token is `unauthorized`, a config problem (78). An unreachable bus on a post, a
// send or a reply may also have committed, so it gets the note too (retryNoteFor). The bus's own
// text is scrubbed of the token, in case a bus echoes the header it was sent.
func busProblem(err error, call hostedCall, token string) error {
	note, onUnreachable := retryNoteFor(call)
	be := &busclient.Error{Code: busclient.CodeProtocol, What: "an error that is not the bus client's", Valid: "a *busclient.Error", Fix: "report this as a bug"}
	errors.As(err, &be)
	p := &problem.Problem{Kind: problem.Unavailable, What: "bus " + be.Code + ": " + be.What, Valid: be.Valid, Fix: be.Fix}
	switch {
	case be.Code == "invalid":
		p.Kind = problem.Usage
	case be.Code == "internal", be.Code == busclient.CodeProtocol, be.Code == busclient.CodeTimeout:
		p.Kind, p.Fix = problem.Internal, be.Fix+note
	case be.Code == busclient.CodeUnauthorized:
		p.Kind = problem.Config // the human's to fix, and nothing committed: no retry note
	case be.Code == busclient.CodeUnreachable && onUnreachable:
		p.Fix += note
	}
	p.Fix += sessionHint(be, call)
	p.What, p.Valid, p.Fix = scrub(p.What, token), scrub(p.Valid, token), scrub(p.Fix, token)
	return p
}

// sessionHint is the sentence added to a refused send or inbox about how its session was, or was
// not, named. The wire field (writer or reader) is one the user never typed, so the advice names the
// flags, and only for the send and inbox verbs, which read them. The advice to use a session token
// also goes to `call send` and `call inbox`. Any other refusal gets none.
func sessionHint(be *busclient.Error, call hostedCall) string {
	field := map[string]string{"send": "writer", "inbox": "reader"}[call.tool]
	if field == "" {
		return ""
	}
	if _, named := call.args[field]; named {
		return namedHint(be, field, call.sessionFlags)
	}
	return unnamedHint(be, field, call.sessionFlags)
}

// namedHint is for a call that named its session: a forbidden on that field gets the advice to leave
// it out if the token is a session token. It is conditional because the bus refuses a crew token on
// the same field, for a name that is not registered in the crew.
func namedHint(be *busclient.Error, field string, flags bool) string {
	if flags && be.Code == "forbidden" && be.What == field {
		return "; if your token is a session token, it already names its session: drop --as and unset YH_BUS_SESSION"
	}
	return ""
}

// unnamedHint is for a call that named no session. An invalid on the field gets --as,
// YH_BUS_SESSION and a session token. A forbidden on token is the bus requiring a session token, so
// only that is advised, whichever verb made the call, and only if the bus's own fix does not.
func unnamedHint(be *busclient.Error, field string, flags bool) string {
	switch {
	case be.Code == "forbidden" && be.What == "token" && !strings.Contains(be.Fix, "token create --session"):
		return "; use a session token (token create --session <name>)"
	case be.Code == "invalid" && be.What == field && flags:
		return "; no session was named: pass --as <session> or export YH_BUS_SESSION, or use a session token"
	}
	return ""
}

// retryNoteFor is the note a failure that may have left a write committed carries, and whether an
// unreachable bus gets it too. It names the retry that is safe for the tool: a post by its handle,
// a send by its id and rev (a short kind has no id, so by its kind and re). A reply is not
// idempotent, so its note says to read the thread first. A read has nothing that may have
// committed, so it gets no note. Any other tool may be reached through `call`, which has no flags
// of its own to name, so the note is neutral (and the send note names arguments, not flags).
func retryNoteFor(call hostedCall) (note string, onUnreachable bool) {
	switch call.tool {
	case "post":
		return retryNote, true
	case "send":
		if _, long := call.args["id"]; long {
			return fmt.Sprintf(sendNote, "id and rev"), true
		}
		return fmt.Sprintf(sendNote, "kind and re"), true
	case "reply":
		return replyNote, true
	case "inbox", "thread", "item", "answers":
		return "", false
	}
	return callNote, false
}

// scrub replaces the token wherever s repeats it.
func scrub(s, token string) string { return strings.ReplaceAll(s, token, scrubbed) }
