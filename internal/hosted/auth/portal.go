package auth

import (
	"crypto/subtle"
	"fmt"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// portal verifies a Duet portal token (yhq_). There is only ever one live, so the store hands
// over its row and the hash in it is compared, in constant time, with the presented token's. A
// token's kind is its prefix: a node's hash is never looked up here and a portal's never as a node.
func (v *Verifier) portal(h string) (bus.Principal, error) {
	row, ok, err := v.store.LiveDuetPortal()
	if err != nil {
		return bus.Principal{}, fmt.Errorf("auth: duet portal lookup: %w", err)
	}
	if !ok || !row.Revoked.IsZero() || subtle.ConstantTimeCompare([]byte(h), []byte(row.Hash)) != 1 {
		return bus.Principal{}, ErrInvalid
	}
	if at := v.now(); at.Sub(row.LastUsed) >= touchEvery {
		// As for a node: the last-used time is a convenience for `token list`.
		_ = v.store.TouchDuetPortal(row.Name, at)
	}
	return bus.Principal{Kind: bus.PrincipalDuet, Name: "duet"}, nil
}
