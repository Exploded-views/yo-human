package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

func TestPrincipalOfNothingIsTheZeroPrincipal(t *testing.T) {
	if p := principalOf(nil); p != (bus.Principal{}) {
		t.Errorf("principalOf(nil) = %+v, want the zero Principal", p)
	}
}

func TestHostOfBadOriginMatchesNothing(t *testing.T) {
	if got := hostOf("://not a url"); got != "" {
		t.Errorf("hostOf(bad) = %q, want empty, which matches no host", got)
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = "bus.example.com"
	if hostIs(r, "") {
		t.Error("an empty configured host matched")
	}
	r.Host = ""
	if hostIs(r, "bus.example.com") {
		t.Error("an empty Host matched")
	}
}

// TestNewDefaultsAndNoExtra: a zero tool deadline becomes 5 s, and with no extra handler every
// path but /mcp and /healthz is 404 under the MCP host.
func TestNewDefaultsAndNoExtra(t *testing.T) {
	h := New(bus.New(nil, time.Now, bus.Limits{}), auth.NewVerifier(nil, time.Now, time.Minute),
		Config{PublicURL: "https://bus.example.com", ApproveOrigin: "https://approve.example.com"}, nil)
	for _, p := range []string{"/oauth/github/callback", "/.well-known/oauth-protected-resource/mcp"} {
		r := httptest.NewRequest(http.MethodGet, p, nil)
		r.Host = "bus.example.com"
		w := httptest.NewRecorder()
		h.MCP.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s with no extra handler: %d, want 404", p, w.Code)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/approve/x", nil)
	r.Host = "approve.example.com"
	w := httptest.NewRecorder()
	h.Approve.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Errorf("/approve/x with no approval handler: %d, want 404", w.Code)
	}
}

// tokens is a one-node auth.TokenStore.
type tokens struct{ hash string }

func (t tokens) NodeByHash(h string) (bus.Node, bool, error) {
	return bus.Node{Name: "ci-1", Swarm: "crew"}, h == t.hash, nil
}
func (tokens) AccessByHash(string) (bus.Access, bool, error)   { return bus.Access{}, false, nil }
func (tokens) DeskByHash(string) (bus.Desk, bool, error)       { return bus.Desk{}, false, nil }
func (tokens) StarterByHash(string) (bus.Starter, bool, error) { return bus.Starter{}, false, nil }
func (tokens) TouchNode(string, time.Time) error               { return nil }
func (tokens) LiveDuetPortal() (bus.DuetPortal, bool, error)   { return bus.DuetPortal{}, false, nil }
func (tokens) TouchDuetPortal(string, time.Time) error         { return nil }
func (tokens) RegisteredSession(string) (bus.Registered, bool, error) {
	return bus.Registered{}, false, nil
}

// TestPipelineBoundsTheWholeRequest: the context a request reaches the MCP handler with ends at
// the tool deadline plus the longest wait a call may ask for, which also bounds a JSON-RPC batch
// of calls.
func TestPipelineBoundsTheWholeRequest(t *testing.T) {
	tok, hash, err := auth.Mint(auth.PrefixNode)
	if err != nil {
		t.Fatal(err)
	}
	s := &service{cfg: Config{ToolDeadline: 3 * time.Second, PublicURL: "https://bus.example.com"}}
	var left time.Duration
	var has bool
	probe := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		d, ok := r.Context().Deadline()
		left, has = time.Until(d), ok
	})
	h := s.mcpPipeline(auth.NewVerifier(tokens{hash}, time.Now, time.Minute), probe)
	r := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	r.Header.Set("Authorization", "Bearer "+tok)
	h.ServeHTTP(httptest.NewRecorder(), r)
	if want := 3*time.Second + bus.MaxWait; !has || left > want || left < want-2*time.Second {
		t.Errorf("deadline in %v (set %v), want about %v", left, has, want)
	}
}

// TestHostIsFailsClosedOnEmptyHosts: an empty Host never matches, even an empty configured host.
func TestHostIsFailsClosedOnEmptyHosts(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = ""
	if hostIs(r, "") {
		t.Error("an empty Host matched an empty configured host")
	}
}

// TestNewRefusesAnUnusableOrigin: a public or approve origin with no host would match a request
// with no host, so New refuses to start with one.
func TestNewRefusesAnUnusableOrigin(t *testing.T) {
	for _, c := range []Config{
		{PublicURL: "", ApproveOrigin: "https://approve.example.com"},
		{PublicURL: "https://bus.example.com", ApproveOrigin: ""},
		{PublicURL: "://bad", ApproveOrigin: "https://approve.example.com"},
		{PublicURL: "https://bus.example.com", ApproveOrigin: "https:///path"},
		{PublicURL: "https://bus.example.com", ApproveOrigin: "https://bus.example.com"},
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("New(%+v) did not refuse", c)
				}
			}()
			New(bus.New(nil, time.Now, bus.Limits{}), auth.NewVerifier(nil, time.Now, time.Minute), c, nil)
		}()
	}
}
