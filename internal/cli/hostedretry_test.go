package cli

import (
	"net/http"
	"testing"
	"time"
)

// A call of a tool the CLI has no verb for gets a neutral note on a timeout, and none on an
// unreachable bus: it does not know what the tool writes, and it must not name flags `call` lacks.
func TestHostedRetryNoteOfAnUnknownTool(t *testing.T) {
	old := hostedTimeout
	hostedTimeout = 50 * time.Millisecond
	t.Cleanup(func() { hostedTimeout = old })
	release := make(chan struct{})
	b := newFakeBus(t, func(busCall, http.ResponseWriter) { <-release })
	s := crewSandbox(t, b)
	r := s.do("", "call", "--hosted", "relay", "--args-json", "{}")
	close(release)
	r.fails(t, "call timeout", ExitInternal, "the call may have committed a write: check before retrying")
	mustNotContain(t, "call timeout stderr", r.err, "--handle", "a post", "--id")
	b = newFakeBus(t, structured(`{}`))
	s = crewSandbox(t, b)
	b.srv.Close()
	r = s.do("", "call", "--hosted", "relay", "--args-json", "{}")
	r.fails(t, "call unreachable", ExitFailed, "unreachable")
	mustNotContain(t, "call unreachable stderr", r.err, "committed", "--handle")
}

// The retry note names the tool's own safe retry: a post by its handle, a send by its id and rev
// (or, for a short kind with no id, its kind and re). A read has nothing that may have committed.
func TestHostedRetryNoteMatchesTheTool(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
		not  []string
	}{
		{"post", []string{"post", "--hosted", "--handle", "h1", "--severity", "low", "--urgency", "digest", "--title", "T"},
			[]string{"a post may have committed", "same --handle"}, []string{"a send"}},
		{"send long kind", []string{"send", "--hosted", "--as", "me", "--kind", "info", "--id", "me-1", "--rev", "1"},
			[]string{"a send may have been stored", "same id and rev and the same content is safe (unchanged)"}, []string{"--handle", "a post"}},
		{"send short kind", []string{"send", "--hosted", "--as", "me", "--kind", "ack", "--re", "a-1@1"},
			[]string{"a send may have been stored", "same kind and re and the same content is safe (unchanged)"}, []string{"--handle", "id and rev"}},
		{"call of send", []string{"call", "--hosted", "send", "--args-json", `{"writer":"me","kind":"info","id":"me-1","rev":1}`},
			[]string{"a send may have been stored", "same id and rev"}, []string{"--handle", "--id", "--rev"}},
		{"reply", []string{"reply", "--hosted", "--thread", "t", "--body", "x"},
			[]string{"a reply may have been stored", "a retry may store it twice", "read the thread (yo-human item --hosted <id>) before retrying"}, []string{"--handle", "a post"}},
		{"inbox", []string{"inbox", "--hosted", "--as", "me"}, nil, []string{"committed", "stored", "--handle"}},
		{"thread", []string{"thread", "--hosted", "--id", "a"}, nil, []string{"committed", "stored", "--handle"}},
		{"item", []string{"item", "--hosted", "a"}, nil, []string{"committed", "stored", "--handle"}},
		{"answers", []string{"answers", "--hosted"}, nil, []string{"committed", "stored", "--handle"}},
	}
	for _, c := range cases {
		// A timeout.
		old := hostedTimeout
		hostedTimeout = 50 * time.Millisecond
		release := make(chan struct{})
		b := newFakeBus(t, func(busCall, http.ResponseWriter) { <-release })
		s := crewSandbox(t, b)
		r := s.do("", c.args...)
		close(release)
		hostedTimeout = old
		r.fails(t, c.name+" timeout", ExitInternal, "timeout")
		mustContain(t, c.name+" timeout stderr", r.err, c.want...)
		mustNotContain(t, c.name+" timeout stderr", r.err, c.not...)

		// A bus that cannot be reached.
		b = newFakeBus(t, structured(`{}`))
		s = crewSandbox(t, b)
		b.srv.Close()
		r = s.do("", c.args...)
		r.fails(t, c.name+" unreachable", ExitFailed, "unreachable")
		mustContain(t, c.name+" unreachable stderr", r.err, c.want...)
		mustNotContain(t, c.name+" unreachable stderr", r.err, c.not...)
	}
}
