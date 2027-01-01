package bus

import "time"

// content is what a message says: two messages with the same key and the same content are one
// message sent twice. A comparable struct, so == does it; times are compared as instants.
type content struct {
	Kind   MsgKind
	To     string
	Scope  string
	Needs  string
	Class  string
	Due    int64
	Eta    int64
	Re     string
	Dep    string
	Sup    string
	Model  string
	By     string
	Via    string
	Body   string
	Detail string
}

func unixNano(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixNano()
}

func contentOf(m CrewMessage) content {
	return content{Kind: m.Kind, To: m.To, Scope: m.Scope, Needs: m.Needs, Class: m.Class, Due: unixNano(m.Due), Eta: unixNano(m.Eta),
		Re: m.Re, Dep: m.Dep, Sup: m.Sup, Model: m.Model, By: m.By, Via: m.Via, Body: m.Body, Detail: m.Detail}
}

// sameContent reports whether a and b say the same thing.
func sameContent(a, b CrewMessage) bool { return contentOf(a) == contentOf(b) }

// inert reports whether s can move nothing: root's state is final, or a proven writer relays
// another's word.
func inert(root, s CrewMessage) bool {
	final := root.State == StateRootDone || root.State == StateRootRevoked
	return final || (s.WriterVerified && s.By != s.Writer)
}

// nextState is the derived state of root after the short message s, which names root's current rev
// (design 8, PROTOCOL 5.1a). ack, nack and blocked count only from the root's to (each moves open
// to acked), and a done only from the to: the attribution is by, never the writer alone. The
// sender closes it only with a revoke, or with a higher rev (which is a new row), and a sender who
// is also the to closes it as the to. done and revoked are final. With a proven writer (a session
// token) only the session's own word counts: a relayed one is stored and shown (via marks it) and
// changes nothing. With a crew token by decides.
func nextState(root, s CrewMessage) RootState {
	if inert(root, s) {
		return root.State
	}
	switch s.Kind {
	case MsgAck, MsgNack, MsgBlocked:
		if s.By == root.To && root.State == StateRootOpen {
			return StateRootAcked
		}
	case MsgDone:
		if s.By == root.To {
			return StateRootDone
		}
	case MsgRevoke:
		if s.By == root.By {
			return StateRootRevoked
		}
	}
	return root.State
}
