package bus

import "time"

// MsgKind is the kind of a crew message (PROTOCOL 5.1). Long kinds carry an id and a rev; short
// kinds carry neither, only re, and are keyed by (writer, kind, re).
type MsgKind string

// The kinds M3.5 slice s1 accepts.
const (
	MsgTask    MsgKind = "task"
	MsgAsk     MsgKind = "ask"
	MsgAnswer  MsgKind = "answer"
	MsgInfo    MsgKind = "info"
	MsgAck     MsgKind = "ack"
	MsgDone    MsgKind = "done"
	MsgNack    MsgKind = "nack"
	MsgRevoke  MsgKind = "revoke"
	MsgBlocked MsgKind = "blocked"
)

// Role is a session's role in its crew.
type Role string

// The roles s1 knows.
const (
	RoleMember Role = "member"
	RoleLead   Role = "lead"
)

// RootState is the derived state of a long message at its current rev (design 8).
type RootState string

// The derived states.
const (
	StateRootOpen       RootState = "open"
	StateRootAcked      RootState = "acked"
	StateRootDone       RootState = "done"
	StateRootRevoked    RootState = "revoked"
	StateRootSuperseded RootState = "superseded"
)

// LaneDirect is the one lane s1 has: messages addressed to a session of the reader's own crew.
const LaneDirect = "direct"

// Registered is one row of the registry projection: a session, its one crew, its fleet-wide
// unique id prefix and its role.
type Registered struct {
	Session, Crew, Prefix string
	Role                  Role
}

// CrewMessage is one envelope line on the bus. Every text field is data a session wrote. Crew,
// Seq, Created and State are set by the bus, never by the sender.
type CrewMessage struct {
	Seq     int64
	Crew    string
	Created time.Time
	State   RootState // a long kind's derived state; empty on a short kind

	Writer, ID string
	// WriterVerified is set by the bus: true when the writer was proven by a session token, false
	// when only named.
	WriterVerified bool
	Rev            int
	Kind           MsgKind
	To, Scope      string
	Needs          string
	Class          string
	Due, Eta       time.Time
	Re, Dep        string
	Sup, Model     string
	By, Via        string
	Body           string
	Detail         string
}

// SendResult is the stored message and what the send did.
type SendResult struct {
	Message CrewMessage
	Outcome Outcome
}

// OutcomeSuperseded says a higher rev, or a short kind with new content, became the latest.
const OutcomeSuperseded Outcome = "superseded"

// InboxQuery is one read of a session's direct lane. Since, when set, overrides the stored cursor;
// Ack, when set, moves the stored cursor and nothing else does.
type InboxQuery struct {
	Reader string
	Since  *int64
	Ack    *int64
	Wait   time.Duration
	Kinds  []MsgKind
	Scope  string
}

// InboxResult is a page of messages, Next (the safe point to ack) and Resume (the seq to pass back
// as Since to carry on).
type InboxResult struct {
	Messages []CrewMessage
	Next     int64
	Resume   int64
}

// InboxRead is what a Store needs to list one reader's messages.
type InboxRead struct {
	Crew, Reader string
	After        int64
	Kinds        []MsgKind
	Scope        string
	Limit        int
	Scan         int // at most this many of the crew's messages after After are looked at
}

// InboxPage is what a Store returns for one InboxRead: the matching messages, the seq of the last
// message it looked at (Through), and whether the scan stopped at the cap with more to look at.
// With a full page of matches, Through is the last match.
type InboxPage struct {
	Messages []CrewMessage
	Through  int64
	Capped   bool
}

// CrewThread is a root at its latest rev, the messages that name it in re, and its derived state.
// Listed by scope, Replies is empty and only ReplyCount is given.
type CrewThread struct {
	Root       CrewMessage
	Replies    []CrewMessage
	ReplyCount int
	State      RootState
}

// The crew message limits.
const (
	MaxMessageBody = 1000 // characters
	MaxInbox       = 100
	MaxInboxScan   = 1000 // messages of the crew one inbox read looks at, those it skips included
	MaxThreads     = 50
	MaxReplies     = 200
	MaxRev         = 999999999 // nine digits, as a re names it
)
