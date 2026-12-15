package app

import (
	"strings"
	"testing"
	"time"
)

// The due watcher is off by default, with a 5m grace.
func TestDueNudgeDefaultsOffWithFiveMinuteGrace(t *testing.T) {
	cfg, err := LoadConfig(envOf(with()))
	if err != nil || cfg.DueNudge || cfg.DueNudgeGrace != 5*time.Minute {
		t.Errorf("DueNudge=%v grace=%v err=%v, want off, 5m", cfg.DueNudge, cfg.DueNudgeGrace, err)
	}
}

func TestDueNudgeOnNeedsCrewToolsOn(t *testing.T) {
	cfg, err := LoadConfig(envOf(with("YH_DUE_NUDGE", "on", "YH_CREW_TOOLS", "on")))
	if err != nil || !cfg.DueNudge {
		t.Errorf("DueNudge=%v err=%v, want on", cfg.DueNudge, err)
	}
	for _, kv := range [][]string{{"YH_DUE_NUDGE", "on"}, {"YH_DUE_NUDGE", "on", "YH_CREW_TOOLS", "off"}} {
		_, err := LoadConfig(envOf(with(kv...)))
		if err == nil || !strings.Contains(err.Error(), "YH_DUE_NUDGE") || !strings.Contains(err.Error(), "YH_CREW_TOOLS") {
			t.Errorf("%v: err = %v, want a refusal naming YH_DUE_NUDGE and YH_CREW_TOOLS", kv, err)
		}
	}
}

func TestDueNudgeOffNeedsNoCrewTools(t *testing.T) {
	cfg, err := LoadConfig(envOf(with("YH_DUE_NUDGE", "off")))
	if err != nil || cfg.DueNudge {
		t.Errorf("DueNudge=%v err=%v, want off and no error", cfg.DueNudge, err)
	}
}

func TestDueNudgeRefusesABadValue(t *testing.T) {
	for _, bad := range []string{"yes", "ON", "1", "true"} {
		if _, err := LoadConfig(envOf(with("YH_DUE_NUDGE", bad, "YH_CREW_TOOLS", "on"))); err == nil || !strings.Contains(err.Error(), "YH_DUE_NUDGE") {
			t.Errorf("%q: err = %v, want a refusal naming YH_DUE_NUDGE", bad, err)
		}
	}
}

func TestDueNudgeGraceRange(t *testing.T) {
	for _, c := range []struct {
		val  string
		want time.Duration
	}{{"0", 0}, {"0s", 0}, {"24h", 24 * time.Hour}, {"90s", 90 * time.Second}} {
		cfg, err := LoadConfig(envOf(with("YH_DUE_NUDGE_GRACE", c.val)))
		if err != nil || cfg.DueNudgeGrace != c.want {
			t.Errorf("%q: grace=%v err=%v, want %v", c.val, cfg.DueNudgeGrace, err, c.want)
		}
	}
	for _, bad := range []string{"25h", "24h1s", "-1s", "abc"} {
		if _, err := LoadConfig(envOf(with("YH_DUE_NUDGE_GRACE", bad))); err == nil || !strings.Contains(err.Error(), "YH_DUE_NUDGE_GRACE") {
			t.Errorf("%q: err = %v, want a refusal naming YH_DUE_NUDGE_GRACE", bad, err)
		}
	}
}
