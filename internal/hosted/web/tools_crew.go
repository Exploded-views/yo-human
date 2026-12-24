package web

import (
	"context"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// crewTools registers the three crew message tools on a node's server (M3.5 slice s1). They are
// the node's only: the crew is the token's swarm, never an argument, and a message of another crew
// is never returned. The registry is set by the local `registry set` command, never over MCP.
func (s *service) crewTools(srv *mcp.Server, b *bus.Bus) {
	addTool(s, srv, "send", "Send an envelope message to a session of your own crew: kinds task, ask, answer, info (with an id and a rev) and ack, done, nack, revoke, blocked (with re, and no id). writer is the sending session, registered in your crew, and an id's prefix must be its own. A higher rev supersedes; the same rev with the same content changes nothing. With a session token the writer is the token's session. With a session token, a relayed ack, nack, blocked, done or revoke (by with via) is stored but changes no state.",
		false, nil, func(ctx context.Context, p bus.Principal, in sendIn) (any, error) { return crewSend(ctx, b, p, in) })
	addTool(s, srv, "inbox", "Read the direct lane of one session of your crew: messages addressed to reader, and replies in threads it wrote, after since (or after its stored cursor). Reading moves nothing; ack moves the reader's stored cursor to that seq, never lower. One call looks at a bounded number of messages and may return none: pass resume as since to carry on (next is the safe point to ack). With wait_seconds it waits for news. With a session token the reader is the token's session.",
		true, inboxWait, func(ctx context.Context, p bus.Principal, in inboxIn) (any, error) { return crewInbox(ctx, b, p, in) })
	addTool(s, srv, "thread", "Read the thread of one message id, or the threads of one scope, in your crew: the root at its latest rev, the messages naming it in re, and its derived state (open, acked, done, revoked or superseded).",
		true, nil, func(ctx context.Context, p bus.Principal, in threadIn) (any, error) {
			return crewThreads(ctx, b, p, in)
		})
}

type sendIn struct {
	Writer string `json:"writer,omitempty" jsonschema:"the sending session; leave it out with a session token, which is the writer; required with a crew token"`
	ID     string `json:"id,omitempty" jsonschema:"a long kind's id: your prefix, a hyphen and a counter, such as aa-31"`
	Rev    int    `json:"rev,omitempty" jsonschema:"a long kind's rev, 1 or more; a higher rev supersedes"`
	Kind   string `json:"kind" jsonschema:"task, ask, answer, info, ack, done, nack, revoke or blocked"`
	To     string `json:"to,omitempty" jsonschema:"a session registered in your own crew; a long kind needs it, a short kind defaults to the writer of the message it names"`
	Scope  string `json:"scope,omitempty" jsonschema:"a node, or repo#N or repo@sha"`
	Needs  string `json:"needs,omitempty" jsonschema:"owner or none; required on a long kind"`
	Class  string `json:"class,omitempty" jsonschema:"D or G"`
	Due    string `json:"due,omitempty" jsonschema:"the ack deadline, RFC 3339; required on an ask and a task"`
	Eta    string `json:"eta,omitempty" jsonschema:"when the work should be done, RFC 3339; required on a task"`
	Re     string `json:"re,omitempty" jsonschema:"the id@rev of the message this answers; required on a short kind"`
	Dep    string `json:"dep,omitempty" jsonschema:"rulings this rests on, comma-separated name@rev"`
	Sup    string `json:"sup,omitempty" jsonschema:"the id@rev of a message this supersedes"`
	Model  string `json:"model,omitempty" jsonschema:"such as opus"`
	By     string `json:"by,omitempty" jsonschema:"the author: your own writer name, or with via the original author, a session of your crew"`
	Via    string `json:"via,omitempty" jsonschema:"your own writer name, when by is someone else; with a session token such a relayed short kind changes no state"`
	Body   string `json:"body,omitempty" jsonschema:"one line, at most 1000 characters; required on a long kind"`
	Detail string `json:"detail,omitempty" jsonschema:"at most 16384 bytes"`
}

// message is the bus message the call describes. Crew, seq, created and state are never the
// caller's: they are not arguments.
func (in sendIn) message(due, eta time.Time) bus.CrewMessage {
	return bus.CrewMessage{Writer: in.Writer, ID: in.ID, Rev: in.Rev, Kind: bus.MsgKind(in.Kind), To: in.To, Scope: in.Scope,
		Needs: in.Needs, Class: in.Class, Due: due, Eta: eta, Re: in.Re, Dep: in.Dep, Sup: in.Sup, Model: in.Model, By: in.By,
		Via: in.Via, Body: in.Body, Detail: in.Detail}
}

type crewMsgWire struct {
	Seq            int64  `json:"seq"`
	Crew           string `json:"crew"`
	Created        string `json:"created"`
	State          string `json:"state"`
	Writer         string `json:"writer"`
	WriterVerified bool   `json:"writer_verified"`
	ID             string `json:"id"`
	Rev            int    `json:"rev"`
	Kind           string `json:"kind"`
	To             string `json:"to"`
	Scope          string `json:"scope"`
	Needs          string `json:"needs"`
	Class          string `json:"class"`
	Due            string `json:"due"`
	Eta            string `json:"eta"`
	Re             string `json:"re"`
	Dep            string `json:"dep"`
	Sup            string `json:"sup"`
	Model          string `json:"model"`
	By             string `json:"by"`
	Via            string `json:"via"`
	Body           string `json:"body"`
	Detail         string `json:"detail"`
}

// optTS is a time as RFC 3339, or "" for a time that was never set.
func optTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

// parseOptTS reads an optional time the caller sent; "" is the zero time.
func parseOptTS(field, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return parseTS(field, s)
}

func crewMsgOf(m bus.CrewMessage) crewMsgWire {
	return crewMsgWire{Seq: m.Seq, Crew: m.Crew, Created: ts(m.Created), State: string(m.State), Writer: m.Writer,
		WriterVerified: m.WriterVerified, ID: m.ID, Rev: m.Rev, Kind: string(m.Kind), To: m.To, Scope: m.Scope, Needs: m.Needs, Class: m.Class, Due: optTS(m.Due), Eta: optTS(m.Eta), Re: m.Re,
		Dep: m.Dep, Sup: m.Sup, Model: m.Model, By: m.By, Via: m.Via, Body: m.Body, Detail: m.Detail}
}

func crewMsgsOf(in []bus.CrewMessage) []crewMsgWire {
	out := make([]crewMsgWire, 0, len(in))
	for _, m := range in {
		out = append(out, crewMsgOf(m))
	}
	return out
}

type sendOut struct {
	envelope
	Message crewMsgWire `json:"message"`
	Outcome string      `json:"outcome"`
}

func crewSend(ctx context.Context, b *bus.Bus, p bus.Principal, in sendIn) (any, error) {
	due, err := parseOptTS("due", in.Due)
	if err != nil {
		return nil, err
	}
	eta, err := parseOptTS("eta", in.Eta)
	if err != nil {
		return nil, err
	}
	res, err := b.Send(ctx, p, in.message(due, eta))
	if err != nil {
		return nil, err
	}
	return sendOut{v1(), crewMsgOf(res.Message), string(res.Outcome)}, nil
}

type inboxIn struct {
	Reader      string   `json:"reader,omitempty" jsonschema:"the session whose lane to read; leave it out with a session token; required with a crew token"`
	Since       *int64   `json:"since,omitempty" jsonschema:"read after this seq, instead of after the reader's stored cursor; 0 or more, such as the resume of a previous result"`
	Ack         *int64   `json:"ack,omitempty" jsonschema:"move the reader's stored cursor to this seq (never lower, never past the newest in your crew); 0 or more"`
	WaitSeconds int      `json:"wait_seconds,omitempty" jsonschema:"0 to 25: how long to wait for news when there is none"`
	Kinds       []string `json:"kinds,omitempty" jsonschema:"only these kinds"`
	Scope       string   `json:"scope,omitempty" jsonschema:"only this scope"`
}

type crewInboxOut struct {
	envelope
	Messages []crewMsgWire `json:"messages"`
	Next     int64         `json:"next"`
	Resume   int64         `json:"resume"`
}

// inboxWait is the part of an inbox call's deadline that is its own wait, clamped to what the bus
// allows; an out-of-range wait is refused later, by crewInbox.
func inboxWait(in inboxIn) time.Duration {
	return min(max(time.Duration(in.WaitSeconds)*time.Second, 0), bus.MaxWait)
}

func crewInbox(ctx context.Context, b *bus.Bus, p bus.Principal, in inboxIn) (any, error) {
	if in.WaitSeconds < 0 || in.WaitSeconds > int(bus.MaxWait/time.Second) {
		return nil, invalid("wait_seconds", "0 to 25")
	}
	kinds := make([]bus.MsgKind, 0, len(in.Kinds))
	for _, k := range in.Kinds {
		kinds = append(kinds, bus.MsgKind(k))
	}
	res, err := b.CrewInbox(ctx, p, bus.InboxQuery{Reader: in.Reader, Since: in.Since, Ack: in.Ack,
		Wait: time.Duration(in.WaitSeconds) * time.Second, Kinds: kinds, Scope: in.Scope})
	if err != nil {
		return nil, err
	}
	return crewInboxOut{v1(), crewMsgsOf(res.Messages), res.Next, res.Resume}, nil
}

type threadIn struct {
	ID    string `json:"id,omitempty" jsonschema:"one message id; exactly one of id and scope"`
	Scope string `json:"scope,omitempty" jsonschema:"every root with this scope, newest first, at most 50, each with its reply_count and no replies"`
}

type crewThreadWire struct {
	Root       crewMsgWire   `json:"root"`
	Replies    []crewMsgWire `json:"replies"`
	ReplyCount int           `json:"reply_count"`
	State      string        `json:"state"`
}

type threadOut struct {
	envelope
	Threads []crewThreadWire `json:"threads"`
}

func crewThreads(ctx context.Context, b *bus.Bus, p bus.Principal, in threadIn) (any, error) {
	ths, err := b.Threads(ctx, p, in.ID, in.Scope)
	if err != nil {
		return nil, err
	}
	out := make([]crewThreadWire, 0, len(ths))
	for _, t := range ths {
		out = append(out, crewThreadWire{Root: crewMsgOf(t.Root), Replies: crewMsgsOf(t.Replies), ReplyCount: t.ReplyCount, State: string(t.State)})
	}
	return threadOut{v1(), out}, nil
}
