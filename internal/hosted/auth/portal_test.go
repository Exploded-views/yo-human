package auth_test

import (
	"context"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

var duetP = bus.Principal{Kind: bus.PrincipalDuet, Name: "duet"}

func portalStore(token string) *fakeStore {
	s := newStore()
	s.portal = &bus.DuetPortal{Name: "portal", Hash: auth.Hash(token), Created: t0}
	return s
}

func TestMintDuetPortalShape(t *testing.T) {
	token, hash := mint(t, auth.PrefixDuetPortal)
	if !regexp.MustCompile(`^yhq_[a-z2-7]{52}$`).MatchString(token) || len(token) != 56 {
		t.Fatalf("a portal token has the wrong shape: length %d", len(token))
	}
	if !regexp.MustCompile(`yh[narhdxq]_[a-z2-7]{52}`).MatchString(token) || hash != auth.Hash(token) {
		t.Fatal("a portal token misses the gitleaks shape or its hash is not Hash(token)")
	}
}

func TestVerifyDuetPortalIsDuet(t *testing.T) {
	token, _ := mint(t, auth.PrefixDuetPortal)
	s, now := portalStore(token), t0.Add(time.Hour)
	p, exp, err := verifier(s, &now).Verify(context.Background(), token)
	if err != nil || p != duetP || !exp.IsZero() {
		t.Fatalf("p=%+v exp=%v err=%v, want Duet with no expiry", p, exp, err)
	}
	if p.Swarm != "" {
		t.Fatal("the portal's Duet is scoped to a swarm")
	}
}

func TestVerifyDuetPortalTouchesAtMostOncePerMinute(t *testing.T) {
	token, _ := mint(t, auth.PrefixDuetPortal)
	s, now := portalStore(token), t0.Add(time.Hour)
	v := verifier(s, &now)
	for range 3 {
		if _, _, err := v.Verify(context.Background(), token); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.touches) != 1 || s.touches[0] != "portal:portal" {
		t.Fatalf("touches = %v, want one for the portal", s.touches)
	}
	now = now.Add(2 * time.Minute)
	if _, _, err := v.Verify(context.Background(), token); err != nil || len(s.touches) != 2 {
		t.Fatalf("after two minutes: err=%v touches=%v", err, s.touches)
	}
}

func TestVerifyDuetPortalTouchFailureDoesNotFailAuth(t *testing.T) {
	token, _ := mint(t, auth.PrefixDuetPortal)
	s, now := portalStore(token), t0.Add(time.Hour)
	touchFails := &touchFailStore{fakeStore: s}
	if _, _, err := verifier(touchFails, &now).Verify(context.Background(), token); err != nil {
		t.Fatalf("a failed last-used write failed the request: %v", err)
	}
}

type touchFailStore struct{ *fakeStore }

func (touchFailStore) TouchDuetPortal(string, time.Time) error { return errors.New("disk full") }

func TestVerifyDuetPortalRefusesWrongRevokedAndAbsent(t *testing.T) {
	token, _ := mint(t, auth.PrefixDuetPortal)
	other, _ := mint(t, auth.PrefixDuetPortal)
	now := t0.Add(time.Hour)
	revoked := portalStore(token)
	revoked.portal.Revoked = t0.Add(time.Minute)
	for name, c := range map[string]struct {
		s   *fakeStore
		tok string
	}{
		"another portal token": {portalStore(token), other},
		"a revoked token":      {revoked, token},
		"no portal at all":     {newStore(), token},
		"a truncated token":    {portalStore(token), token[:55]},
	} {
		if p, _, err := verifier(c.s, &now).Verify(context.Background(), c.tok); !errors.Is(err, auth.ErrInvalid) || p != (bus.Principal{}) {
			t.Errorf("%s: p=%+v err=%v, want ErrInvalid", name, p, err)
		}
	}
}

func TestPortalAndNodeTokensNeverCross(t *testing.T) {
	portal, _ := mint(t, auth.PrefixDuetPortal)
	node, nodeHash := mint(t, auth.PrefixNode)
	s, now := portalStore(portal), t0.Add(time.Hour)
	s.nodes[nodeHash] = bus.Node{Name: "ci-1", Swarm: "crew"}
	v := verifier(s, &now)
	p, _, err := v.Verify(context.Background(), node)
	if err != nil || p.Kind != bus.PrincipalNode || p == duetP {
		t.Fatalf("a node token verified as %+v, err=%v", p, err)
	}
	// The same body under the other prefix: a token's kind is its prefix's store, never a guess.
	for name, swapped := range map[string]string{
		"a portal body under yhn_": auth.PrefixNode + portal[4:],
		"a node body under yhq_":   auth.PrefixDuetPortal + node[4:],
		"a node body under yha_":   auth.PrefixAccess + node[4:],
	} {
		if p, _, err := v.Verify(context.Background(), swapped); !errors.Is(err, auth.ErrInvalid) || p != (bus.Principal{}) {
			t.Errorf("%s: p=%+v err=%v, want ErrInvalid", name, p, err)
		}
	}
	// A node's hash stored as the portal's must not make a node token a Duet.
	s.portal = &bus.DuetPortal{Name: "portal", Hash: nodeHash, Created: t0}
	if p, _, err := v.Verify(context.Background(), auth.PrefixDuetPortal+node[4:]); err == nil || p == duetP {
		t.Fatalf("a node body under yhq_ gave %+v", p)
	}
}

func TestVerifyDuetPortalStoreFailureIsNotInvalid(t *testing.T) {
	token, _ := mint(t, auth.PrefixDuetPortal)
	s, now := portalStore(token), t0.Add(time.Hour)
	s.err = errors.New("db down")
	_, _, err := verifier(s, &now).Verify(context.Background(), token)
	if err == nil || errors.Is(err, auth.ErrInvalid) || strings.Contains(err.Error(), token) {
		t.Fatalf("err=%v, want a store error that holds no token", err)
	}
}

// TestPortalHashIsComparedInConstantTime: the stored hash is the secret the verifier guards, so
// it is compared with crypto/subtle, never with == (a timing difference would be unobservable in
// a behaviour test, so the source is read).
func TestPortalHashIsComparedInConstantTime(t *testing.T) {
	src, err := os.ReadFile("portal.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if !strings.Contains(text, "subtle.ConstantTimeCompare") {
		t.Fatal("portal.go does not use subtle.ConstantTimeCompare")
	}
	if regexp.MustCompile(`(?m)(==|!=)\s*row\.Hash|row\.Hash\s*(==|!=)`).MatchString(text) {
		t.Fatal("portal.go compares the stored hash with == or !=")
	}
}
