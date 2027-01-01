package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// A session token is a node token bound to one registry row. Verify proves the binding on every
// call: the row must exist and still be in the token's crew.

// sessionStore is a store holding one session token for s1 in crew c1, and returns its token.
func sessionStore(t *testing.T) (*fakeStore, string) {
	t.Helper()
	s := newStore()
	token, h := mint(t, "yhn_")
	s.nodes[h] = bus.Node{Name: "s1", Swarm: "c1", Session: "s1", Created: t0}
	return s, token
}

func TestVerifySessionToken(t *testing.T) {
	s, token := sessionStore(t)
	s.sessions["s1"] = bus.Registered{Session: "s1", Crew: "c1", Prefix: "ss", Role: bus.RoleMember}
	now := t0
	p, exp, err := verifier(s, &now).Verify(context.Background(), token)
	want := bus.Principal{Kind: bus.PrincipalNode, Name: "s1", Swarm: "c1", Session: "s1"}
	if err != nil || p != want || !exp.IsZero() {
		t.Fatalf("p=%+v exp=%v err=%v, want %+v", p, exp, err, want)
	}
}

func TestVerifySessionTokenUnregisteredIsInvalid(t *testing.T) {
	s, token := sessionStore(t) // no registry row
	now := t0
	if _, _, err := verifier(s, &now).Verify(context.Background(), token); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("err=%v, want ErrInvalid", err)
	}
}

func TestVerifySessionTokenMovedCrewIsInvalid(t *testing.T) {
	s, token := sessionStore(t)
	s.sessions["s1"] = bus.Registered{Session: "s1", Crew: "c2", Prefix: "ss", Role: bus.RoleMember}
	now := t0
	if _, _, err := verifier(s, &now).Verify(context.Background(), token); !errors.Is(err, auth.ErrInvalid) {
		t.Fatalf("err=%v, want ErrInvalid", err)
	}
}

func TestVerifySessionTokenRegistryErrorIsNotInvalid(t *testing.T) {
	s, token := sessionStore(t)
	s.sessions["s1"] = bus.Registered{Session: "s1", Crew: "c1", Prefix: "ss", Role: bus.RoleMember}
	s.regErr = errors.New("disk I/O error")
	now := t0
	_, _, err := verifier(s, &now).Verify(context.Background(), token)
	if err == nil || errors.Is(err, auth.ErrInvalid) || strings.Contains(err.Error(), token[4:]) || strings.Contains(err.Error(), auth.Hash(token)) {
		t.Fatalf("err=%v, want a store error that holds no token or hash", err)
	}
}

func TestVerifyCrewTokenSkipsRegistry(t *testing.T) {
	s, now := newStore(), t0
	token, h := mint(t, "yhn_")
	s.nodes[h] = bus.Node{Name: "ci-1", Swarm: "crew", Created: t0}
	p, _, err := verifier(s, &now).Verify(context.Background(), token)
	if err != nil || p.Session != "" || p.Name != "ci-1" {
		t.Fatalf("p=%+v err=%v, want a crew principal with no session", p, err)
	}
	if s.regCalls != 0 {
		t.Errorf("RegisteredSession was called %d times for a crew token, want 0", s.regCalls)
	}
}
