package bus

import "time"

// The credential rows a token store returns. They carry no token and no hash: a lookup is by
// hash, and nothing past it needs either. A zero Revoked means the credential is live.

// Node is a node token's row: the swarm it speaks for.
type Node struct {
	Name, Swarm                string
	Created, LastUsed, Revoked time.Time
	// Session is the session a session token is bound to; empty for a crew token.
	Session string
}

// Starter is a desk starter's row (yhd_). It has no swarm.
type Starter struct {
	Name                       string
	Created, LastUsed, Revoked time.Time
}

// Desk is a desk human token's row (yhh_). It lives YH_DESK_TTL from Created.
type Desk struct {
	Created, Revoked time.Time
}

// Access is an OAuth access token's row (yha_, Duet). It is filled by Task 10.
type Access struct {
	Expires, Revoked time.Time
}

// DuetPortal is the row of the long-lived Duet token behind the Cloudflare MCP portal (yhq_).
// Unlike the other rows it carries the stored hash, because the verifier compares it in
// constant time: there is only ever one live portal token, so it is read whole, not looked up.
type DuetPortal struct {
	Name, Hash                 string
	Created, LastUsed, Revoked time.Time
}

// TokenKind says which store a listed token lives in.
type TokenKind string

// The kinds `token list` shows.
const (
	TokenNode       TokenKind = "node"
	TokenStarter    TokenKind = "desk-starter"
	TokenDuetPortal TokenKind = "duet-portal"
)

// TokenRow is a token as `token list` shows it: Shown is the token's first 8 characters.
type TokenRow struct {
	Kind                       TokenKind
	Name, Swarm, Shown         string
	Session                    string // the registered session a session token is bound to; empty for a crew token
	Created, LastUsed, Revoked time.Time
}
