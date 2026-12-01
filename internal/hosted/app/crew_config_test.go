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

func TestWebConfigFollowsTheCrewToolsSwitch(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, on := range []bool{true, false} {
		w := webConfig(Config{CrewTools: on, PublicURL: "https://bus.example.com", ApproveOrigin: "https://approve.example.com"}, log)
		if w.CrewTools != on || w.PublicURL != "https://bus.example.com" || w.ApproveOrigin != "https://approve.example.com" || w.Log != log {
			t.Errorf("CrewTools=%v: web config %+v", on, w)
		}
	}
}
