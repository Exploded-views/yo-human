package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// AfterEnqueue installs a hook that runs once the message is on disk and before any send, so a test
// can make a resolve land at exactly that point.
func AfterEnqueue(p *Pipeline, f func()) { p.afterEnqueue = f }

// AfterClose installs a hook that runs inside Resolve right after the incident is marked closed,
// while the incident lock is held.
func AfterClose(p *Pipeline, f func()) { p.afterClose = f }

// FingerprintOf exposes the destination fingerprint, so a test can queue an entry as the pipeline would.
var FingerprintOf = fingerprintOf

// AddReached exposes the merge of a delivery into an incident's reach records.
var AddReached = addReached

// BeforeLand installs a hook that runs in landed, after a send succeeded and before the incident
// lock is taken to record it.
func BeforeLand(p *Pipeline, f func()) { p.beforeLand = f }

// BeforeAdmit installs a hook that runs when a flush has claimed a message waiting for its incident
// check, before it takes the incident lock to check it.
func BeforeAdmit(p *Pipeline, f func()) { p.beforeAdmit = f }

// SettleTransient claims the queued entry key and settles it as a transient failure that took the
// given time of the given budget, under a context whose deadline has passed: what a send leaves
// behind when it started with budget left and ran for took.
func SettleTransient(p *Pipeline, key string, took, budget time.Duration) error {
	c, ok, err := p.d.Store.Claim(key)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("claim %s: no such entry", key)
	}
	var pl payload
	if err := json.Unmarshal(c.Data, &pl); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b := &batch{p: p, now: p.d.Now()}
	_, err = b.settleTransient(ctx, sendOutcome{c: c, pl: pl, err: errors.New("down"), took: took, budget: budget})
	return err
}

// SendBudget exposes sendBudget for a pipeline.
func SendBudget(ctx context.Context, p *Pipeline, started time.Time) time.Duration {
	return (&batch{p: p}).sendBudget(ctx, started)
}
