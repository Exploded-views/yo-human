package bus

import (
	"context"
	"slices"
	"strconv"
	"strings"
)

// crewNode is needNode for the crew tools, which a walled swarm may not use: the client wall allows
// typed lines only, and these tools carry free text. In required mode they also refuse a crew token.
func (b *Bus) crewNode(p Principal, to string) *Error {
	if e := needNode(p, to); e != nil {
		return e
	}
	if b.isWalled(p.Swarm) {
		return &Error{Code: CodeForbidden, What: "swarm", Valid: "a crew that is not behind the client wall",
			Fix: "a walled swarm carries typed lines only; the crew message tools are not for it"}
	}
	if p.Session == "" && b.l.RequireSessionTokens {
		return &Error{Code: CodeForbidden, What: "token", Valid: "a session token",
			Fix: "use a session token instead of the crew's shared one; whoever runs the bus mints it: token create --session <name>"}
	}
	return nil
}

// bindSession decides who a send or inbox call speaks for. With a session token, an empty name is
// the token's session and any other name is forbidden; the result is proven. With a crew token the
// name must be given, and is only claimed. what is "writer" or "reader".
func (b *Bus) bindSession(p Principal, name, what string) (string, bool, *Error) {
	if p.Session == "" {
		if name == "" {
			return "", false, invalid(what, "a session registered in your crew; required with a crew token")
		}
		return name, false, nil
	}
	if name != "" && name != p.Session {
		return "", false, &Error{Code: CodeForbidden, What: what, Valid: "the session your token is bound to",
			Fix: "leave " + what + " out, or name your own session"}
	}
	return p.Session, true, nil
}

// Send stores a crew message for the node's crew (M3.5 slice s1). The crew is the token's swarm;
// the writer must be a session registered in it, and every session named (to, and by under via)
// must be one too. A message addressed anywhere else is forbidden, and the error names nobody
// else's sessions. The outcome is created, superseded (a higher rev, or a short kind with new
// content) or unchanged (the same key and the same content). Text is data: nothing here builds a
// command or a link from it.
func (b *Bus) Send(ctx context.Context, p Principal, m CrewMessage) (SendResult, error) {
	if e := b.crewNode(p, "send crew messages"); e != nil {
		return SendResult{}, e
	}
	var verified bool
	var e *Error
	if m.Writer, verified, e = b.bindSession(p, m.Writer, "writer"); e != nil {
		return SendResult{}, e
	}
	m.WriterVerified = verified // never the caller's claim
	if e := checkMessage(m); e != nil {
		return SendResult{}, e
	}
	m.Crew = p.Swarm
	var res SendResult
	err := b.s.Tx(ctx, func(x Tx) (err error) {
		res, err = b.sendTx(x, m)
		return err
	})
	if err != nil {
		return SendResult{}, mapStoreErr(err)
	}
	if res.Outcome != OutcomeUnchanged {
		b.committed(m.Crew)
	}
	return res, nil
}

func (b *Bus) sendTx(x Tx, m CrewMessage) (SendResult, error) {
	w, err := member(x, m.Crew, m.Writer, "writer")
	if err != nil {
		return SendResult{}, err
	}
	m, target, err := resolve(x, w, m)
	if err != nil {
		return SendResult{}, err
	}
	if m.ID == "" {
		return b.sendShort(x, m, target)
	}
	return b.sendLong(x, m)
}

// member is the registered session named, if it is registered in crew: a session of another crew
// and one that does not exist are the same refusal.
func member(x Reader, crew, session, what string) (Registered, error) {
	r, found, err := x.Registered(session)
	if err != nil {
		return Registered{}, err
	}
	if !found || r.Crew != crew {
		return Registered{}, &Error{Code: CodeForbidden, What: what, Valid: "a session registered in your own crew",
			Fix: "name a session of your own crew; a session is added to a crew with `registry set`"}
	}
	return r, nil
}

// resolve checks the writer's id prefix and the sessions and messages m names, and fills what the
// sender may leave out: by is the writer unless via is, and a short kind's to is the writer of
// the message it names. It returns the message that re names, for a short kind.
func resolve(x Tx, w Registered, m CrewMessage) (CrewMessage, CrewMessage, error) {
	if m.ID != "" && idPrefix(m.ID) != w.Prefix {
		return m, CrewMessage{}, &Error{Code: CodePrefixNotWriter, What: "id", Valid: "an id whose prefix is the writer's own",
			Fix: "use your own prefix; another session's ids are not yours to write"}
	}
	m, err := resolveNames(x, m)
	if err != nil {
		return m, CrewMessage{}, err
	}
	target, err := visible(x, m.Crew, m.Re)
	if err == nil {
		_, err = visible(x, m.Crew, m.Sup)
	}
	if err != nil {
		return m, CrewMessage{}, err
	}
	if m.To == "" {
		m.To = target.Writer
	}
	return m, target, nil
}

// resolveNames defaults by to the writer, refuses a reserved author as resolved (a session
// registered under a reserved name does not get to write as that author), and checks that by under
// via and to are sessions of the crew.
func resolveNames(x Tx, m CrewMessage) (CrewMessage, error) {
	if m.Via == "" {
		m.By = m.Writer
	}
	if slices.Contains(reservedBy, m.By) {
		return m, reservedByErr()
	}
	if m.Via != "" {
		if _, err := member(x, m.Crew, m.By, "by"); err != nil {
			return m, err
		}
	}
	if m.To != "" {
		if _, err := member(x, m.Crew, m.To, "to"); err != nil {
			return m, err
		}
	}
	return m, nil
}

// visible is the message the id@rev ref names in crew, or not_found; an empty ref names nothing.
// A message of another crew is not visible, and looks like one that does not exist.
func visible(x Tx, crew, ref string) (CrewMessage, error) {
	if ref == "" {
		return CrewMessage{}, nil
	}
	id, rev, _ := strings.Cut(ref, "@")
	n, _ := strconv.Atoi(rev) // the shape check allows only digits
	m, found, err := x.CrewAt(crew, id, n)
	if err == nil && !found {
		err = &Error{Code: CodeNotFound, What: "message", Valid: "the id@rev of a message in your crew",
			Fix: "check the id and rev, and read the thread again"}
	}
	return m, err
}

// store writes m as a new row, with the time and the state the bus decides.
func (b *Bus) store(x Tx, m CrewMessage, outcome Outcome) (SendResult, error) {
	m.Created = b.now().UTC()
	m.State = ""
	if m.ID != "" {
		m.State = StateRootOpen
	}
	seq, err := x.CrewInsert(m)
	m.Seq = seq
	return SendResult{Message: m, Outcome: outcome}, err
}

// sendLong applies the rev rules (design 7): a higher rev supersedes, the same rev with the same
// content is unchanged and with other content invalid, a lower rev is stale_revision.
func (b *Bus) sendLong(x Tx, m CrewMessage) (SendResult, error) {
	cur, found, err := x.CrewLatest(m.Crew, m.ID)
	switch {
	case err != nil:
		return SendResult{}, err
	case !found:
		return b.store(x, m, OutcomeCreated)
	case m.Rev < cur.Rev:
		return SendResult{}, &Error{Code: CodeStaleRevision, What: "rev", Valid: "a rev above the current rev, " + strconv.Itoa(cur.Rev),
			Fix: "read the thread and send again with a higher rev"}
	case m.Rev == cur.Rev && sameContent(cur, m):
		return SendResult{Message: cur, Outcome: OutcomeUnchanged}, nil
	case m.Rev == cur.Rev:
		return SendResult{}, invalid("rev", "a higher rev: this rev was sent with other content")
	}
	res, err := b.store(x, m, OutcomeSuperseded)
	if err != nil {
		return SendResult{}, err
	}
	return res, x.CrewSetState(m.Crew, m.ID, cur.Rev, StateRootSuperseded)
}

// sendShort keys a short kind by (writer, kind, re): the same content again is unchanged, new
// content becomes the new latest with the old one kept. A short kind naming the root's current
// rev then moves the root's derived state.
func (b *Bus) sendShort(x Tx, m, target CrewMessage) (SendResult, error) {
	cur, found, err := x.CrewLatestShort(m.Crew, m.Writer, m.Kind, m.Re)
	if err != nil {
		return SendResult{}, err
	}
	outcome := OutcomeCreated
	if found {
		if sameContent(cur, m) {
			return SendResult{Message: cur, Outcome: OutcomeUnchanged}, nil
		}
		outcome = OutcomeSuperseded
	}
	res, err := b.store(x, m, outcome)
	if err != nil {
		return SendResult{}, err
	}
	return res, foldState(x, res.Message, target)
}

// foldState moves the derived state of the root s names, if s names its current rev.
func foldState(x Tx, s, target CrewMessage) error {
	latest, _, err := x.CrewLatest(s.Crew, target.ID) // target exists, so there is a latest
	if err != nil || latest.Rev != target.Rev {
		return err
	}
	if next := nextState(latest, s); next != latest.State {
		return x.CrewSetState(s.Crew, latest.ID, latest.Rev, next)
	}
	return nil
}
