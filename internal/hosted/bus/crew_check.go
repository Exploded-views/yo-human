package bus

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The shape checks on a crew message: everything that needs nothing from the store. Every field is
// untrusted data a session wrote; none is ever built into a command or a link (constitution VIII).

var (
	prefixRE    = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,30}[a-z0-9])?$`)
	crewIDRE    = regexp.MustCompile(`^[a-z][a-z0-9-]*-[0-9]{1,9}$`)
	crewRefRE   = regexp.MustCompile(`^([a-z][a-z0-9-]*-[0-9]{1,9})@([1-9][0-9]{0,8})$`)
	crewScopeRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/@#:+-]{0,127}$`)
	modelRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,31}$`)
	depRE       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}(@[0-9]{1,9})?$`)

	longKinds  = []MsgKind{MsgTask, MsgAsk, MsgAnswer, MsgInfo}
	shortKinds = []MsgKind{MsgAck, MsgDone, MsgNack, MsgRevoke, MsgBlocked}
	// reservedBy are the authors only a later slice's principals may use: the owner's word (3), an
	// owner script, the watch-writer and the bus's own default.
	reservedBy = []string{"owner", "owner-script", "watcher", "default"}
)

const maxDeps = 16

// ValidPrefix reports whether s may be a session's id prefix: a lowercase letter, then lowercase
// letters, digits and hyphens, ending in a letter or digit, at most 32 characters. An id is the
// prefix, a hyphen and a counter, so a prefix never ends in a hyphen.
func ValidPrefix(s string) bool { return prefixRE.MatchString(s) }

// reservedSessions are names no session may be registered under: the reserved authors, the
// principals later slices add and the address words. reservedPrefixes are id prefixes that belong
// to others: the watch-writer's w-N and the spokes' ob-N and th-N (PROTOCOL 5.1).
var (
	reservedSessions = append([]string{"duet", "human", "fleet", "hub", "crew", "crews", "all"}, reservedBy...)
	reservedPrefixes = []string{"w", "ob", "th"}
)

// ReservedSession reports whether no session may be registered under the name s.
func ReservedSession(s string) bool { return slices.Contains(reservedSessions, s) }

// ReservedPrefix reports whether no session may be registered with the id prefix s.
func ReservedPrefix(s string) bool { return slices.Contains(reservedPrefixes, s) }

// reservedByErr is the refusal of a reserved author, wherever by is checked.
func reservedByErr() *Error {
	return &Error{Code: CodeReservedBy, What: "by", Valid: "your own writer name, or the original author when via is your writer name",
		Fix: "send as yourself: the owner's word, owner scripts and the watcher are not for sessions to claim"}
}

// checkMessage is every check on m that needs nothing from the store. The first failure wins.
func checkMessage(m CrewMessage) *Error {
	long := slices.Contains(longKinds, m.Kind)
	if !long && !slices.Contains(shortKinds, m.Kind) {
		return invalid("kind", "task, ask, answer, info, ack, done, nack, revoke or blocked")
	}
	for _, check := range []func(CrewMessage, bool) *Error{checkBy, checkIdent, checkRequired, checkTokens, checkMsgText} {
		if e := check(m, long); e != nil {
			return e
		}
	}
	return nil
}

// checkBy: by is the writer unless via is the writer, and the reserved authors are never allowed.
func checkBy(m CrewMessage, _ bool) *Error {
	switch {
	case slices.Contains(reservedBy, m.By):
		return reservedByErr()
	case m.Via != "" && m.Via != m.Writer:
		return invalid("via", "your own writer name, or empty")
	case m.Via != "" && !ValidName(m.By):
		return invalid("by", "the original author's session name, with via")
	case m.Via == "" && m.By != "" && m.By != m.Writer:
		return invalid("by", "your own writer name, unless via is your writer name")
	}
	return nil
}

// checkIdent: a long kind carries an id and a rev, a short kind neither but a re; re and sup name a
// message as id@rev.
func checkIdent(m CrewMessage, long bool) *Error {
	if !long {
		return checkShortIdent(m)
	}
	switch {
	case !crewIDRE.MatchString(m.ID):
		return invalid("id", "<prefix>-<n>, the prefix being yours, such as aa-31")
	case m.Rev < 1 || m.Rev > MaxRev:
		return invalid("rev", "1 to 999999999")
	case m.Re != "" && !crewRefRE.MatchString(m.Re):
		return invalid("re", "the id@rev of a message, or empty")
	case m.Sup != "" && !crewRefRE.MatchString(m.Sup):
		return invalid("sup", "the id@rev of a message, or empty")
	}
	return nil
}

func checkShortIdent(m CrewMessage) *Error {
	switch {
	case m.ID != "":
		return invalid("id", "empty: a short kind carries no id")
	case m.Rev != 0:
		return invalid("rev", "empty: a short kind carries no rev")
	case !crewRefRE.MatchString(m.Re):
		return invalid("re", "the id@rev of the message it answers")
	}
	return nil
}

// checkRequired: the fields a long kind must carry, and the ones a short kind must not.
func checkRequired(m CrewMessage, long bool) *Error {
	if !long {
		return checkShortExtras(m)
	}
	switch {
	case m.To == "":
		return invalid("to", "a session of your own crew")
	case m.Needs != "owner" && m.Needs != "none":
		return invalid("needs", "owner or none")
	case m.Body == "":
		return invalid("body", "1 to 1000 characters")
	}
	return checkTimes(m)
}

// checkTimes: due is required on an ask and a task, eta on a task.
func checkTimes(m CrewMessage) *Error {
	switch {
	case (m.Kind == MsgAsk || m.Kind == MsgTask) && m.Due.IsZero():
		return invalid("due", "an ack deadline, required on an ask and a task")
	case m.Kind == MsgTask && m.Eta.IsZero():
		return invalid("eta", "when the work should be done, required on a task")
	}
	return nil
}

// checkShortExtras: a short kind may carry needs, class, due, eta and dep, as PROTOCOL's own short
// lines do (a blocked to the lead with needs and class); it has no id, so it supersedes nothing.
func checkShortExtras(m CrewMessage) *Error {
	switch {
	case m.Sup != "":
		return invalid("sup", "empty on a short kind")
	case m.Needs != "" && m.Needs != "owner" && m.Needs != "none":
		return invalid("needs", "owner, none or empty")
	}
	return nil
}

// checkTokens: class, scope, model and dep are short tokens.
func checkTokens(m CrewMessage, _ bool) *Error {
	switch {
	case m.Class != "" && m.Class != "D" && m.Class != "G":
		return invalid("class", "D, G or empty")
	case m.Scope != "" && !crewScopeRE.MatchString(m.Scope):
		return invalid("scope", "a node, or repo#N or repo@sha, at most 128 characters")
	case m.Model != "" && !modelRE.MatchString(m.Model):
		return invalid("model", "a model name such as opus")
	case !validDeps(m.Dep):
		return invalid("dep", "at most 16 comma-separated rulings, each name@rev")
	}
	return nil
}

func validDeps(dep string) bool {
	if dep == "" {
		return true
	}
	parts := strings.Split(dep, ",")
	return len(parts) <= maxDeps && !slices.ContainsFunc(parts, func(p string) bool { return !depRE.MatchString(p) })
}

// checkMsgText: body is one line of at most 1000 characters; detail may have lines, up to MaxDetail bytes.
func checkMsgText(m CrewMessage, _ bool) *Error {
	switch {
	case utf8.RuneCountInString(m.Body) > MaxMessageBody || !textOK(m.Body) || strings.ContainsAny(m.Body, "\n\t"):
		return invalid("body", "one line of at most 1000 characters, valid UTF-8 with no control or format characters")
	case len(m.Detail) > MaxDetail || !textOK(m.Detail):
		return invalid("detail", "at most 16384 bytes of valid UTF-8 with no control or format characters (newline and tab are allowed)")
	}
	return nil
}

func textOK(s string) bool { return utf8.ValidString(s) && !strings.ContainsFunc(s, isRefusedRune) }

// idPrefix is the part of a valid id before its counter.
func idPrefix(id string) string { return id[:strings.LastIndex(id, "-")] }
