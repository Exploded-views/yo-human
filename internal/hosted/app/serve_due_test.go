package app

import (
	"strings"
	"syscall"
	"testing"
)

// serve says "due watcher: started" on stderr when it starts the due watcher and "due watcher:
// stopped" once the watcher has stopped on shutdown. With YH_DUE_NUDGE off it says neither.
const (
	dueStarted = "due watcher: started"
	dueStopped = "due watcher: stopped"
)

func TestServeStartsAndStopsTheDueWatcherWhenOn(t *testing.T) {
	r := startServe(t, serveEnv(t, "YH_CREW_TOOLS", "on", "YH_DUE_NUDGE", "on"))
	if !strings.Contains(r.err.String(), dueStarted) {
		t.Errorf("stderr %q lacks %q", r.err.String(), dueStarted)
	}
	if code := r.signal(t, syscall.SIGTERM); code != ExitOK {
		t.Errorf("exit %d, want 0: %s", code, r.err.String())
	}
	if !strings.Contains(r.err.String(), dueStopped) {
		t.Errorf("stderr %q lacks %q after shutdown", r.err.String(), dueStopped)
	}
}

func TestServeDoesNotStartTheDueWatcherWhenOff(t *testing.T) {
	for _, kv := range [][]string{nil, {"YH_CREW_TOOLS", "on"}, {"YH_CREW_TOOLS", "on", "YH_DUE_NUDGE", "off"}} {
		r := startServe(t, serveEnv(t, kv...))
		if code := r.signal(t, syscall.SIGTERM); code != ExitOK {
			t.Errorf("%v: exit %d, want 0: %s", kv, code, r.err.String())
		}
		if s := r.err.String(); strings.Contains(s, dueStarted) || strings.Contains(s, dueStopped) {
			t.Errorf("%v: stderr %q mentions the due watcher, want it not started", kv, s)
		}
	}
}
