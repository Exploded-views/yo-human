package app

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

// The crew message tools are off unless the operator turns them on, and the setting reaches the listeners.
func TestCrewToolsDefaultOffAndTakeOnAndOff(t *testing.T) {
	for _, c := range []struct {
		val  string
		want bool
	}{{"", false}, {"off", false}, {"on", true}} {
		cfg, err := LoadConfig(envOf(with("YH_CREW_TOOLS", c.val)))
		if err != nil || cfg.CrewTools != c.want {
			t.Errorf("%q: CrewTools=%v err=%v, want %v", c.val, cfg.CrewTools, err, c.want)
		}
	}
	for _, bad := range []string{"yes", "ON", "1"} {
		if _, err := LoadConfig(envOf(with("YH_CREW_TOOLS", bad))); err == nil || !strings.HasPrefix(err.Error(), "YH_CREW_TOOLS:") {
			t.Errorf("%q: err = %v, want a refusal naming the variable", bad, err)
		}
	}
}

// YH_CREW_SESSION_TOKENS is optional (the default) or required; only required turns the refusal on.
func TestCrewSessionTokensConfig(t *testing.T) {
	for _, c := range []struct {
		val  string
		want bool
	}{{"", false}, {"optional", false}, {"required", true}} {
		cfg, err := LoadConfig(envOf(with("YH_CREW_SESSION_TOKENS", c.val)))
		if err != nil || cfg.CrewSessionTokens != c.want {
			t.Errorf("%q: CrewSessionTokens=%v err=%v, want %v", c.val, cfg.CrewSessionTokens, err, c.want)
		}
	}
	for _, bad := range []string{"on", "REQUIRED", "yes", "1"} {
		if _, err := LoadConfig(envOf(with("YH_CREW_SESSION_TOKENS", bad))); err == nil || !strings.HasPrefix(err.Error(), "YH_CREW_SESSION_TOKENS:") {
			t.Errorf("%q: err = %v, want a refusal naming the variable", bad, err)
		}
	}
}

func TestBusLimitsCarrySessionTokenMode(t *testing.T) {
	for _, on := range []bool{true, false} {
		if got := busLimits(Config{CrewSessionTokens: on}, &kicker{}).RequireSessionTokens; got != on {
			t.Errorf("CrewSessionTokens=%v: RequireSessionTokens=%v", on, got)
		}
	}
}

func TestWebConfigFollowsTheCrewToolsSwitch(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, on := range []bool{true, false} {
		w := webConfig(Config{CrewTools: on, PublicURL: "https://bus.example.com", ApproveOrigin: "https://approve.example.com"}, log)
		if w.CrewTools != on || w.PublicURL != "https://bus.example.com" || w.ApproveOrigin != "https://approve.example.com" || w.Log != log {
			t.Errorf("CrewTools=%v: web config %+v", on, w)
		}
	}
}
