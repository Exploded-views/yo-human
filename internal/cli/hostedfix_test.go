package cli

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// An url from the environment gets only a token from the environment: the stored token goes only
// to hosted.url from the user config, so a process that can run yo-human cannot aim it elsewhere.
func TestHostedEnvURLNeedsAnEnvToken(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b) // YH_BUS_URL names the bus
	t.Setenv("YH_BUS_TOKEN", "")
	write(t, s.secretsFile(), "yh-bus-token: yhn_STORED\n")
	r := s.do("", "item", "--hosted", "i1")
	r.fails(t, "env url, stored token", ExitConfig, "YH_BUS_URL needs YH_BUS_TOKEN")
	mustContain(t, "stderr", r.err, "hosted.url")
	mustNotContain(t, "stderr", r.err, "yhn_STORED")
	expect(t, len(b.seen()) == 0, "the stored token went to the url from the environment")

	// With both from the environment it goes; with a config url the stored token goes.
	t.Setenv("YH_BUS_TOKEN", busToken)
	s.do("", "item", "--hosted", "i1").okLine(t, "env url and env token")
}

func TestHostedHelpOnEveryVerb(t *testing.T) {
	s := newSandbox(t)
	for _, verb := range []string{"post", "answers", "item", "reply", "call"} {
		for _, flag := range []string{"-h", "--help"} {
			r := s.do("", verb, "--hosted", flag)
			expect(t, r.code == ExitOK && strings.HasPrefix(r.out, "usage: yo-human "+verb+" --hosted") && r.err == "", "%s %s: %+v", verb, flag, r)
		}
	}
}

func TestHostedTimeoutFlag(t *testing.T) {
	expect(t, hostedTimeout == 8*time.Second, "the default timeout is %s, want 8s (inside a 10 s hook)", hostedTimeout)
	b := newFakeBus(t, func(c busCall, w http.ResponseWriter) {
		time.Sleep(1300 * time.Millisecond)
		structured(`{"v":1,"events":[],"next":0}`)(c, w)
	})
	s := hostedSandbox(t, b)
	for _, bad := range []string{"0s", "999ms", "61s", "-5s", "soon", "10"} {
		s.do("", "item", "--hosted", "i1", "--timeout", bad).fails(t, "--timeout "+bad, ExitUsage, "--timeout")
	}
	expect(t, len(b.seen()) == 0, "a refused timeout reached the bus")
	for _, args := range [][]string{{"post", "--handle", "h"}, {"call", "x"}, {"answers"}} {
		full := append([]string{args[0], "--hosted", "--timeout", "1s"}, args[1:]...)
		s.do("", full...).fails(t, args[0]+" --timeout 1s against a slow bus", ExitInternal, "timeout")
	}
	// The answers wait is added on top of --timeout.
	s.do("", "answers", "--hosted", "--wait", "1", "--timeout", "1s").okLine(t, "answers with a wait")
}

// A post that got no answer from the bus (a 502 from a proxy, a cut-off body) may have committed.
func TestHostedUnreachablePostAdvisesTheSameHandle(t *testing.T) {
	b := newFakeBus(t, httpStatus(502))
	s := hostedSandbox(t, b)
	r := s.do("", "post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T")
	r.fails(t, "post", ExitFailed, "unreachable")
	mustContain(t, "stderr", r.err, "may have committed", "same --handle")
	r = s.do("", "item", "--hosted", "i1")
	r.fails(t, "item", ExitFailed, "unreachable")
	mustNotContain(t, "stderr", r.err, "same --handle")
	r = s.do("", "post", "--hosted", "--handle", "h1", "--json")
	mustContain(t, "json", r.out, "same --handle")
}

// A refused token is the human's to fix, and a refused request cannot have committed: exit 78, no retry.
func TestHostedRefusedTokenIsAConfigProblemWithNoRetryNote(t *testing.T) {
	for _, status := range []int{401, 403} {
		s := hostedSandbox(t, newFakeBus(t, httpStatus(status)))
		r := s.do("", "post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T")
		r.fails(t, "post", ExitConfig, "the bus refused the token")
		mustContain(t, "stderr", r.err, "yo-human secret set yh-bus-token")
		mustNotContain(t, "stderr", r.err, "same --handle", "may have committed")
	}
}

func TestHostedMalformedTimeoutNamesTheUnitsAndTheRange(t *testing.T) {
	s := hostedSandbox(t, newFakeBus(t, structured(`{"v":1}`)))
	for _, bad := range []string{"10", "soon", "5 s", ""} {
		r := s.do("", "item", "--hosted", "i1", "--timeout", bad)
		r.fails(t, "--timeout "+bad, ExitUsage, "--timeout needs a duration with a unit")
		mustContain(t, "stderr", r.err, "1s to 60s")
	}
}

func TestHostedTimeoutSaysItOnce(t *testing.T) {
	old := hostedTimeout
	hostedTimeout = 50 * time.Millisecond
	t.Cleanup(func() { hostedTimeout = old })
	release := make(chan struct{})
	b := newFakeBus(t, func(busCall, http.ResponseWriter) { <-release })
	t.Cleanup(func() { close(release) })
	r := hostedSandbox(t, b).do("", "post", "--hosted", "--handle", "h1")
	expect(t, strings.Count(r.err, "may have committed") == 1 && strings.Count(r.err, "same --handle") == 1, "stderr = %q", r.err)
}

func TestHostedReplyBodyRules(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, b)
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, "body.txt"), "from a file\nsecond line\n")
	base := []string{"reply", "--hosted", "--thread", "t1", "--severity", "low", "--urgency", "digest"}
	s.do("multi\nline\n", append(base, "--body", "-")...).okLine(t, "body on stdin")
	s.do("", append(base, "--body-file", "body.txt")...).okLine(t, "body file")
	got := b.seen()
	if len(got) != 2 {
		t.Fatalf("the bus saw %d calls, want 2", len(got))
	}
	expect(t, got[0].args["body"] == "multi\nline\n" && got[1].args["body"] == "from a file\nsecond line\n", "bodies = %v, %v", got[0].args["body"], got[1].args["body"])
	s.do("", append(base, "--body", "x", "--body-file", "body.txt")...).fails(t, "both", ExitUsage, "both given")
	s.do("", append(base, "--body-file", "missing.txt")...).fails(t, "missing", ExitUsage, "cannot be opened")
	s.do("", base...).fails(t, "no body", ExitUsage, "--body is required")
	s.do("  ", append(base, "--body", "-")...).okLine(t, "a blank body is the bus's to refuse")
	s.do("", "reply", "--hosted", "--thread", "caf\xe9", "--body", "x").fails(t, "thread not UTF-8", ExitUsage, "--thread is not valid UTF-8")
}
