package cli

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/Exploded-views/yo-human/internal/busclient"
	"github.com/Exploded-views/yo-human/internal/problem"
)

const (
	// nodeEntry is the secrets-file entry that holds the node's bus credential (names are lower-case).
	nodeEntry = "yh-bus-token"
	// retryNote is added to every failure that may leave a write committed.
	retryNote = "; a post may have committed, and a retry with the same --handle is safe"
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
// name. A refused token is `unauthorized`, a config problem (78). An unreachable bus on a post may
// also have committed, so it gets the note too. The bus's own text is scrubbed of the token, in
// case a bus echoes the header it was sent.
func busProblem(err error, tool, token string) error {
	be := &busclient.Error{Code: busclient.CodeProtocol, What: "an error that is not the bus client's", Valid: "a *busclient.Error", Fix: "report this as a bug"}
	errors.As(err, &be)
	p := &problem.Problem{Kind: problem.Unavailable, What: "bus " + be.Code + ": " + be.What, Valid: be.Valid, Fix: be.Fix}
	switch {
	case be.Code == "invalid":
		p.Kind = problem.Usage
	case be.Code == "internal", be.Code == busclient.CodeProtocol, be.Code == busclient.CodeTimeout:
		p.Kind, p.Fix = problem.Internal, be.Fix+retryNote
	case be.Code == busclient.CodeUnauthorized:
		p.Kind = problem.Config // the human's to fix, and nothing committed: no retry note
	case be.Code == busclient.CodeUnreachable && tool == "post":
		p.Fix += retryNote
	}
	p.What, p.Valid, p.Fix = scrub(p.What, token), scrub(p.Valid, token), scrub(p.Fix, token)
	return p
}

// scrub replaces the token wherever s repeats it.
func scrub(s, token string) string { return strings.ReplaceAll(s, token, scrubbed) }
