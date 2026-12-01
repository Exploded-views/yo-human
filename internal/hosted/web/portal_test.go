package web_test

import (
	"bytes"
	"log"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// edgeHeaders are the headers that come only through the Cloudflare edge.
var edgeHeaders = map[string]string{
	"JWT assertion": "Cf-Access-Jwt-Assertion",
	"user email":    "Cf-Access-Authenticated-User-Email",
}

func withHeader(r req, k, v string) req {
	r.hdr[k] = v
	return r
}

// TestNodeTokenWithEdgeHeaderGets403: a node token that arrives through the Cloudflare edge is
// refused, whichever Cf-Access header shows it, and the body names no token.
func TestNodeTokenWithEdgeHeaderGets403(t *testing.T) {
	h := newHarness(t)
	for name, hdr := range edgeHeaders {
		for _, tok := range []string{h.node, h.other} {
			resp, body := h.do(h.h.MCP, withHeader(mcpPost(tok), hdr, "x"))
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("a node with a %s header: %d, want 403", name, resp.StatusCode)
			}
			if strings.Contains(body, tok) || strings.Contains(body, tok[4:]) || strings.Contains(body, "ci-") {
				t.Errorf("the 403 body names the token or the node: %q", body)
			}
		}
	}
	both := withHeader(withHeader(mcpPost(h.node), "Cf-Access-Jwt-Assertion", "x"), "Cf-Access-Authenticated-User-Email", "x@example.com")
	if resp, _ := h.do(h.h.MCP, both); resp.StatusCode != http.StatusForbidden {
		t.Errorf("a node with both headers: %d, want 403", resp.StatusCode)
	}
}

// TestEmptyEdgeHeaderStillCounts: the header's presence is the signal, not its value.
func TestEmptyEdgeHeaderStillCounts(t *testing.T) {
	h := newHarness(t)
	for name, hdr := range edgeHeaders {
		if resp, _ := h.do(h.h.MCP, withHeader(mcpPost(h.node), hdr, "")); resp.StatusCode != http.StatusForbidden {
			t.Errorf("a node with an empty %s header: %d, want 403", name, resp.StatusCode)
		}
	}
}

// TestEdgeHeaderCaseIsNotASignalGap: Go canonicalises header names, so a lower-case spelling on
// the wire is the same header.
func TestEdgeHeaderCaseIsNotASignalGap(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"cf-access-jwt-assertion", "CF-ACCESS-AUTHENTICATED-USER-EMAIL"} {
		request := "POST /mcp HTTP/1.1\r\nHost: " + mcpHost + "\r\nAuthorization: Bearer " + h.node + "\r\n" + name + ": x\r\n" +
			"Content-Type: application/json\r\nAccept: application/json, text/event-stream\r\n" +
			"Content-Length: " + strconv.Itoa(len(initBody)) + "\r\nConnection: close\r\n\r\n" + initBody
		if status, _ := h.raw(h.h.MCP, request); status != http.StatusForbidden {
			t.Errorf("a node with header %q: %d, want 403", name, status)
		}
	}
}

func TestNodeTokenWithoutEdgeHeaderGets200(t *testing.T) {
	h := newHarness(t)
	if resp, _ := h.do(h.h.MCP, mcpPost(h.node)); resp.StatusCode != http.StatusOK {
		t.Errorf("a node with no edge header: %d, want 200", resp.StatusCode)
	}
	// Other Cloudflare headers are not the signal: a node on the LAN path behind a proxy still works.
	other := withHeader(mcpPost(h.node), "Cf-Connecting-Ip", "192.0.2.1")
	if resp, _ := h.do(h.h.MCP, other); resp.StatusCode != http.StatusOK {
		t.Errorf("a node with Cf-Connecting-Ip: %d, want 200", resp.StatusCode)
	}
}

func TestDuetPortalTokenAcceptedWithAndWithoutEdgeHeaders(t *testing.T) {
	h := newHarness(t)
	if resp, _ := h.do(h.h.MCP, mcpPost(h.portal)); resp.StatusCode != http.StatusOK {
		t.Errorf("the portal token with no edge header: %d, want 200", resp.StatusCode)
	}
	for name, hdr := range edgeHeaders {
		if resp, _ := h.do(h.h.MCP, withHeader(mcpPost(h.portal), hdr, "x")); resp.StatusCode != http.StatusOK {
			t.Errorf("the portal token with a %s header: %d, want 200", name, resp.StatusCode)
		}
	}
	// The existing Duet access token is not refused either.
	if resp, _ := h.do(h.h.MCP, withHeader(mcpPost(h.duet), "Cf-Access-Jwt-Assertion", "x")); resp.StatusCode != http.StatusOK {
		t.Errorf("a Duet access token with an edge header: %d, want 200", resp.StatusCode)
	}
}

// TestPortalTokenHasTheDuetToolSet: the portal's bearer is Duet, so it calls Duet's tools, which
// a node cannot.
func TestPortalTokenHasTheDuetToolSet(t *testing.T) {
	h := newHarness(t)
	// swarm_status and inbox_for_claude are Duet-only: a node has no such tool.
	mustOK(t, h.session(h.portal), "swarm_status", obj{})
	mustOK(t, h.session(h.portal), "inbox_for_claude", obj{})
	for _, tool := range []string{"swarm_status", "inbox_for_claude"} {
		if res, err := call(h.session(h.node), tool, obj{}); err == nil {
			t.Fatalf("a node token called the Duet-only tool %s: %+v", tool, res)
		}
	}
}

func TestInvalidPortalTokenGets401WithoutNamingIt(t *testing.T) {
	h := newHarness(t)
	var logs bytes.Buffer
	oldLog := log.Writer()
	log.SetOutput(&logs)
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer func() { log.SetOutput(oldLog); slog.SetDefault(old) }()

	wrong, _ := mint(t, "yhq_")
	for _, tok := range []string{wrong, h.portal + "x"} {
		resp, body := h.do(h.h.MCP, mcpPost(tok))
		if resp.StatusCode != http.StatusUnauthorized || strings.Contains(body, tok) || strings.Contains(body, tok[4:]) {
			t.Errorf("an invalid portal token: %d %q", resp.StatusCode, body)
		}
	}
	h.tokens.portal = nil // revoked
	resp, body := h.do(h.h.MCP, mcpPost(h.portal))
	if resp.StatusCode != http.StatusUnauthorized || strings.Contains(body, h.portal[4:]) {
		t.Errorf("a revoked portal token: %d %q", resp.StatusCode, body)
	}
	for _, tok := range []string{h.portal, wrong, h.node, h.portal[4:]} {
		if strings.Contains(logs.String(), tok) {
			t.Fatal("a token reached the logs")
		}
	}
}
