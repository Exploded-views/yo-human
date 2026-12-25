package app

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// The due watcher's settings and its goroutine (YH_DUE_NUDGE, YH_DUE_NUDGE_GRACE).
const (
	dueTick         = 60 * time.Second
	maxDueGrace     = 24 * time.Hour
	dueDefaultGrace = "5m"
)

// dueNudge reads YH_DUE_NUDGE (on or off, default off) and YH_DUE_NUDGE_GRACE (a duration from 0
// to 24h, default 5m). On needs the crew tools on, since the nudges are crew messages.
func (l *loader) dueNudge(crewTools bool) (on bool, grace time.Duration) {
	on = l.oneOf("YH_DUE_NUDGE", "off", "off", "on") == "on"
	if on && !crewTools {
		l.fail("YH_DUE_NUDGE", "on needs YH_CREW_TOOLS=on: the nudges are crew messages")
	}
	grace, err := time.ParseDuration(l.str("YH_DUE_NUDGE_GRACE", dueDefaultGrace))
	if err != nil || grace < 0 || grace > maxDueGrace {
		l.fail("YH_DUE_NUDGE_GRACE", "must be a duration such as 5m, from 0 to "+maxDueGrace.String())
	}
	return on, grace
}

// startDueWatcher runs the due watcher until ctx ends and returns a function that waits for it.
// With the watcher off it starts nothing. A failed sweep is logged and the next tick tries again.
func (a admin) startDueWatcher(ctx context.Context, cfg Config, b *bus.Bus, logTo io.Writer) (wait func()) {
	if !cfg.DueNudge {
		return func() {}
	}
	log := slog.New(slog.NewTextHandler(logTo, nil))
	var wg sync.WaitGroup
	a.say("due watcher: started")
	wg.Go(func() {
		tick := time.NewTicker(dueTick)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				a.say("due watcher: stopped")
				return
			case <-tick.C:
				if _, err := b.DueSweep(ctx, now(), cfg.DueNudgeGrace); err != nil && ctx.Err() == nil {
					log.Error("due watcher: sweep failed", "err", err)
				}
			}
		}
	})
	return wg.Wait
}
