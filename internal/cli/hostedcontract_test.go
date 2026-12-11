package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/auth"
	"github.com/Exploded-views/yo-human/internal/hosted/bus"
	"github.com/Exploded-views/yo-human/internal/hosted/db"
	"github.com/Exploded-views/yo-human/internal/hosted/policy"
	"github.com/Exploded-views/yo-human/internal/hosted/web"
)

// The contract test: the CLI's hosted commands against the real bus handler (internal/hosted/web
// over a bus and a database in a temp directory), so the wire shape the CLI speaks is pinned to
// the one the bus serves. A change on either side that breaks the other fails here.

const realBusHost = "bus.example.com"

// nodeTokens is an auth.TokenStore holding one node.
type nodeTokens struct{ hash string }

func (n nodeTokens) NodeByHash(h string) (bus.Node, bool, error) {
	return bus.Node{Name: "ci-1", Swarm: "crew"}, h == n.hash, nil
}

func (nodeTokens) AccessByHash(string) (bus.Access, bool, error) {
	return bus.Access{}, false, nil
}

func (nodeTokens) DeskByHash(string) (bus.Desk, bool, error) {
	return bus.Desk{}, false, nil
}

func (nodeTokens) StarterByHash(string) (bus.Starter, bool, error) {
	return bus.Starter{}, false, nil
}

func (nodeTokens) TouchNode(string, time.Time) error {
	return nil
}

// A node-only fake holds no Duet portal token.
func (nodeTokens) LiveDuetPortal() (bus.DuetPortal, bool, error) {
	return bus.DuetPortal{}, false, nil
}

func (nodeTokens) TouchDuetPortal(string, time.Time) error {
	return nil
}

func (nodeTokens) RegisteredSession(string) (bus.Registered, bool, error) {
	return bus.Registered{}, false, nil
}

// startRealBus serves the MCP handler on a loopback listener and returns its url, a node's token
// and the bus, so a test can act as Duet.
func startRealBus(t *testing.T) (url, token string, b *bus.Bus) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "data")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(dir, "bus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	tok, hash, err := auth.Mint(auth.PrefixNode)
	if err != nil {
		t.Fatal(err)
	}
	b = bus.New(d, time.Now, bus.Limits{LinkHosts: []string{"github.com"}, Policy: policy.Policy{V: 1}})
	h := web.New(b, auth.NewVerifier(nodeTokens{hash}, time.Now, 15*time.Minute), web.Config{
		PublicURL: "https://" + realBusHost, ApproveOrigin: "https://approve.example.com", ToolDeadline: 5 * time.Second,
		Approve: http.NotFoundHandler(),
	}, http.NotFoundHandler())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = realBusHost // the handler serves only its own host; the tunnel would set it
		h.MCP.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, tok, b
}

// oneObject parses stdout as exactly one line holding a JSON object.
func oneObject(t *testing.T, out string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil || strings.Count(out, "\n") != 1 {
		t.Fatalf("stdout %q is not one JSON object: %v", out, err)
	}
	return m
}

func TestHostedCommandsAgainstTheRealBus(t *testing.T) {
	url, token, b := startRealBus(t)
	s := newSandbox(t)
	t.Setenv("YH_BUS_URL", url)
	t.Setenv("YH_BUS_TOKEN", token)

	ok := func(args ...string) map[string]any {
		t.Helper()
		r := s.do("", args...)
		if r.code != ExitOK || r.err != "" {
			t.Fatalf("%s: %+v", args[0], r)
		}
		return oneObject(t, r.out)
	}

	post := []string{"post", "--hosted", "--handle", "q1", "--kind", "question", "--severity", "normal", "--urgency", "digest",
		"--title", "Which port?", "--summary", "8080 or 9090", "--detail", "the service binds one of them"}
	posted := ok(post...)
	has(t, "post", posted, map[string]any{"v": 1.0, "outcome": "created", "item.handle": "q1", "item.swarm": "crew", "item.revision": 1.0, "item.kind": "question"})
	id := fmt.Sprint(dig(posted, "item", "id"))
	// The same handle and content again is a no-op: a timed-out retry is safe.
	has(t, "repost", ok(post...), map[string]any{"outcome": "unchanged"})

	has(t, "item", ok("item", "--hosted", id), map[string]any{"v": 1.0, "item.id": id, "item.title": "Which port?"})
	reply := ok("reply", "--hosted", "--thread", id, "--body", "thanks", "--severity", "low", "--urgency", "digest")
	has(t, "reply", reply, map[string]any{"message.body": "thanks", "message.thread_id": id, "message.from": "ci-1"})

	// Nothing has been answered yet, and the node's own doings are left out of its answers.
	before := ok("answers", "--hosted", "--wait", "0")
	has(t, "answers before an answer", before, map[string]any{"events": []any{}})

	// Duet answers; the node reads it after the cursor it was given.
	duet := bus.Principal{Kind: bus.PrincipalDuet, Name: "duet"}
	if _, err := b.RecordAnswer(context.Background(), duet, bus.AnswerInput{ItemID: id, Revision: 1, Text: "use 8080", HumanTS: time.Now()}); err != nil {
		t.Fatal(err)
	}
	after := ok("answers", "--hosted", "--since", fmt.Sprint(before["next"]), "--wait", "1")
	has(t, "answers after an answer", after, map[string]any{"events.0.type": "answer_recorded", "events.0.item_id": id, "events.0.record.text": "use 8080"})

	// call reaches the same tools by name, with the arguments as written.
	has(t, "call item", ok("call", "--hosted", "item", "--args-json", `{"id":"`+id+`"}`), map[string]any{"item.id": id})
}

// dig follows a path of object keys and list indexes through a decoded JSON value.
func dig(v any, path ...string) any {
	for _, key := range path {
		switch x := v.(type) {
		case map[string]any:
			v = x[key]
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(x) {
				return nil
			}
			v = x[i]
		default:
			return nil
		}
	}
	return v
}

// has checks the value at each dotted path of m against want.
func has(t *testing.T, label string, m map[string]any, want map[string]any) {
	t.Helper()
	for path, w := range want {
		if got := dig(m, strings.Split(path, ".")...); !reflect.DeepEqual(got, w) {
			t.Errorf("%s: %s = %v, want %v (result %v)", label, path, got, w, m)
		}
	}
}

// The bus's refusals reach the CLI as the exit codes the contract names.
func TestHostedRefusalsFromTheRealBus(t *testing.T) {
	url, token, _ := startRealBus(t)
	s := newSandbox(t)
	t.Setenv("YH_BUS_URL", url)
	t.Setenv("YH_BUS_TOKEN", token)

	// invalid: the bus names the field (here, a post that gives no severity: the schema refuses it).
	s.do("", "post", "--hosted", "--handle", "h", "--kind", "question", "--title", "T").fails(t, "invalid", ExitUsage, "bus invalid")
	// not_found: an id that does not exist.
	s.do("", "item", "--hosted", "nope").fails(t, "not_found", ExitFailed, "bus not_found")
	// an unknown tool: a node has no record_answer.
	s.do("", "call", "--hosted", "record_answer", "--args-json", `{}`).fails(t, "unknown tool", ExitFailed, "bus unknown_tool")
	// a wrong token is a 401 at the door.
	t.Setenv("YH_BUS_TOKEN", "yhn_not_a_token")
	s.do("", "item", "--hosted", "nope").fails(t, "wrong token", ExitConfig, "HTTP 401")
}
