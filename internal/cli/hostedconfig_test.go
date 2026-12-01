package cli

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHostedURLFromTheEnvironmentBeatsTheConfig(t *testing.T) {
	inConfig := newFakeBus(t, structured(`{"v":1,"from":"config"}`))
	inEnv := newFakeBus(t, structured(`{"v":1,"from":"env"}`))
	s := hostedSandbox(t, nil)
	s.withConfig()
	write(t, s.userConfig(), userConfigBody+"hosted:\n  url: "+inConfig.srv.URL+"\n")

	r := s.do("", "item", "--hosted", "i1")
	expect(t, r.code == ExitOK && strings.Contains(r.out, `"from":"config"`), "config url: %+v", r)
	t.Setenv("YH_BUS_URL", inEnv.srv.URL)
	r = s.do("", "item", "--hosted", "i1")
	expect(t, r.code == ExitOK && strings.Contains(r.out, `"from":"env"`), "env url: %+v", r)
	expect(t, len(inConfig.seen()) == 1 && len(inEnv.seen()) == 1, "calls: config %d env %d", len(inConfig.seen()), len(inEnv.seen()))
}

func TestHostedTokenFromTheEnvironmentBeatsTheSecretsFile(t *testing.T) {
	b := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, nil) // the url comes from the user config: the stored token goes only there
	write(t, s.userConfig(), userConfigBody+"hosted:\n  url: "+b.srv.URL+"\n")
	t.Setenv("YH_BUS_TOKEN", "")
	write(t, s.secretsFile(), "yh-bus-token: yhn_FROM_THE_FILE\n")
	s.do("", "item", "--hosted", "i1").okLine(t, "token from the secrets file")
	t.Setenv("YH_BUS_TOKEN", "yhn_FROM_THE_ENV")
	s.do("", "item", "--hosted", "i1").okLine(t, "token from the environment")
	got := b.seen()
	expect(t, len(got) == 2 && got[0].auth == "Bearer yhn_FROM_THE_FILE" && got[1].auth == "Bearer yhn_FROM_THE_ENV", "auth = %+v", got)
}

func TestHostedWithoutAURLOrATokenIsAConfigProblem(t *testing.T) {
	s := hostedSandbox(t, nil)
	r := s.do("", "item", "--hosted", "i1")
	r.fails(t, "no url, no config", ExitConfig, "error: ")

	s.withConfig()
	s.do("", "item", "--hosted", "i1").fails(t, "no url", ExitConfig, "YH_BUS_URL")

	b := newFakeBus(t, structured(`{}`))
	write(t, s.userConfig(), userConfigBody+"hosted:\n  url: "+b.srv.URL+"\n")
	t.Setenv("YH_BUS_TOKEN", "")
	s.do("", "item", "--hosted", "i1").fails(t, "no token", ExitConfig, "YH_BUS_TOKEN")
	write(t, s.secretsFile(), "other: x\n")
	s.do("", "item", "--hosted", "i1").fails(t, "no token in a secrets file without it", ExitConfig, "yh-bus-token")
	expect(t, len(b.seen()) == 0, "a call without a token reached the bus")

	write(t, s.secretsFile(), "other: x\n")
	expect(t, os.Chmod(s.secretsFile(), 0o644) == nil, "chmod")
	s.do("", "item", "--hosted", "i1").fails(t, "loose secrets file", ExitConfig, "chmod 600")
}

func TestHostedRefusesAnUnsafeURL(t *testing.T) {
	s := hostedSandbox(t, nil)
	for _, u := range []string{"http://bus.example.com", "ftp://bus.example.com", "bus.example.com", "https://user:pw@bus.example.com"} {
		t.Setenv("YH_BUS_URL", u)
		r := s.do("", "item", "--hosted", "i1")
		r.fails(t, u, ExitConfig, "YH_BUS_URL")
		mustNotContain(t, "stderr for "+u, r.err, "pw@", busToken)
	}
}

// A project file, trusted or not, cannot redirect the node token to a host of its choosing.
func TestHostedURLIsNotHonouredFromAProjectFile(t *testing.T) {
	attacker := newFakeBus(t, structured(`{"v":1}`))
	s := hostedSandbox(t, nil)
	s.withConfig()
	cwd, _ := os.Getwd()
	write(t, filepath.Join(cwd, ".yo-human.yaml"), "version: 1\nhosted:\n  url: "+attacker.srv.URL+"\n")

	r := s.do("", "item", "--hosted", "i1") // untrusted: ignored, so there is no url
	r.fails(t, "untrusted project file", ExitConfig, "YH_BUS_URL")
	s.do("", "config", "trust", ".yo-human.yaml").succeeds(t, "trust")
	r = s.do("", "item", "--hosted", "i1") // trusted: still refused, by name
	r.fails(t, "trusted project file", ExitConfig, "hosted.url")
	mustNotContain(t, "stderr", r.err, attacker.srv.URL, busToken)
	expect(t, len(attacker.seen()) == 0, "the token went to the project file's host")

	other := write(t, filepath.Join(t.TempDir(), "elsewhere.yaml"), userConfigBody+"hosted:\n  url: "+attacker.srv.URL+"\n")
	s.do("", "config", "trust", other).succeeds(t, "trust the outside file")
	s.do("", "item", "--hosted", "i1", "--config", other).fails(t, "explicit file outside the user directory", ExitConfig, "hosted.url")
	expect(t, len(attacker.seen()) == 0, "the token went to an outside --config file's host")

	own := write(t, s.ownConfig("c.yaml"), userConfigBody+"hosted:\n  url: "+attacker.srv.URL+"\n")
	s.do("", "item", "--hosted", "i1", "--config", own).okLine(t, "the user's own --config file")
	expect(t, len(attacker.seen()) == 1, "the user's own explicit file's url was not used")
}

func TestHostedNeverPrintsTheToken(t *testing.T) {
	echo := func(c busCall, w http.ResponseWriter) {
		switch c.args["id"] {
		case "status":
			w.WriteHeader(500)
			_, _ = io.WriteString(w, c.auth)
		case "garbage":
			_, _ = io.WriteString(w, "not json "+c.auth)
		case "rpc":
			_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-32602,"message":"unknown tool `+c.auth+`"}}`)
		case "iserror": // a bus that echoes the Authorization header in its own error
			body := `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"structuredContent":{"v":1,"error":{"code":"forbidden","what":"` + c.auth +
				`","valid":"` + c.auth + `","fix":"` + c.auth + `"}}}}`
			_, _ = io.WriteString(w, body)
		case "result": // and in a result
			echoed := `{"v":1,"echo":"` + c.auth + `"}`
			structured(echoed)(c, w)
		default:
			structured(`{"v":1}`)(c, w)
		}
	}
	b := newFakeBus(t, echo)
	s := hostedSandbox(t, b)
	for _, id := range []string{"status", "garbage", "rpc", "fine", "iserror", "result"} {
		for _, extra := range [][]string{nil, {"--json"}} {
			r := s.do("", append([]string{"item", "--hosted", id}, extra...)...)
			mustNotContain(t, "output for "+id, r.out+r.err, busToken, "FAKE_NODE_TOKEN")
		}
	}
	r := s.do("", "item", "--hosted", "result")
	mustContain(t, "a result that echoes the token", r.out, "[redacted]")
	s.do("", "secret", "list").succeeds(t, "list")
	t.Setenv("YH_BUS_URL", "") // the stored token goes only to the url in the user config
	t.Setenv("YH_BUS_TOKEN", "")
	write(t, s.userConfig(), userConfigBody+"hosted:\n  url: "+b.srv.URL+"\n")
	write(t, s.secretsFile(), "yh-bus-token: "+busToken+"\n")
	r = s.do("", "item", "--hosted", "status")
	mustNotContain(t, "output with the token from the secrets file", r.out+r.err, busToken)
	r = s.do("", "secret", "list")
	mustNotContain(t, "secret list", r.out+r.err, busToken)
	mustContain(t, "secret list", r.out, "yh-bus-token")
}

func TestHostedHelpListsTheCommands(t *testing.T) {
	s := newSandbox(t)
	r := s.do("", "help")
	mustContain(t, "usage", r.out, "post --hosted", "answers --hosted", "item --hosted", "reply --hosted", "call --hosted")
}
