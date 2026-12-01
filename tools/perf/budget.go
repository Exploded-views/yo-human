package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Budget is one scenario's wall-time ceiling, judged on the p95 of its runs, or, for a noisy
// fsync-bound scenario that opts in with median_ms, on the median of medianRuns runs after
// medianWarmup discarded warm-up runs. Exactly one of the two is set.
type Budget struct {
	P95Ms    int `json:"p95_ms,omitempty"`
	MedianMs int `json:"median_ms,omitempty"`
}

// The plan of a median scenario. A command that opens a fresh database and fsyncs misses a p95
// at random on a shared runner (65 to 131 ms against a 20 to 55 ms norm), but the median of 31
// runs moves only when at least 16 of them are slow; the first three runs are discarded so a cold
// cache or a first fsync is not counted.
const (
	medianRuns   = 31
	medianWarmup = 3
)

// IsMedian reports whether the scenario opted in to the median statistic.
func (b Budget) IsMedian() bool { return b.MedianMs > 0 }

// Ms is the ceiling in milliseconds, whichever statistic it bounds.
func (b Budget) Ms() int {
	if b.IsMedian() {
		return b.MedianMs
	}
	return b.P95Ms
}

// Stat names the statistic the budget bounds.
func (b Budget) Stat() string {
	if b.IsMedian() {
		return "median"
	}
	return "p95"
}

// Of is the statistic the budget bounds, taken of samples.
func (b Budget) Of(samples []time.Duration) time.Duration {
	if b.IsMedian() {
		return Median(samples)
	}
	return P95(samples)
}

// validate requires exactly one statistic, with a positive ceiling.
func (b Budget) validate() error {
	switch {
	case b.P95Ms != 0 && b.MedianMs != 0:
		return errors.New("set only one of p95_ms and median_ms")
	case b.MedianMs < 0:
		return errors.New("median_ms must be > 0")
	case b.Ms() <= 0:
		return errors.New("p95_ms must be > 0 (or set median_ms)")
	}
	return nil
}

// Median is the middle of the sorted samples (the upper one when their number is even).
func Median(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

// SamplesLine is the raw samples of a scenario, sorted, in milliseconds on one line, so a reviewer
// can tell noise from a shift.
func SamplesLine(name string, samples []time.Duration) string {
	s := append([]time.Duration(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	parts := make([]string, len(s))
	for i, d := range s {
		parts[i] = fmt.Sprintf("%.1f", float64(d)/float64(time.Millisecond))
	}
	return name + ": samples (ms, sorted): " + strings.Join(parts, " ")
}

// Budgets is perf-budgets.json (crewkit's schema), plus the binary's size.
type Budgets struct {
	Runs       int               `json:"runs"`
	CIHeadroom float64           `json:"ci_headroom"`
	Budgets    map[string]Budget `json:"budgets"`

	// BinaryBytes is the most the built binary may weigh. Zero means no budget, which only a base
	// file from before the budget has. CI headroom does not apply: the size does not vary by load.
	BinaryBytes int64 `json:"binary_bytes"`

	// Runners holds per-runner overlays keyed by GOOS. In CI, on a GOOS with an entry, the entry's
	// budget for a scenario replaces the default as an absolute ceiling, with no headroom.
	Runners map[string]Runner `json:"runners,omitempty"`
}

// Runner is one runner's overlay: CI ceilings measured on that runner, each in the same statistic
// as the scenario's default budget.
type Runner struct {
	Budgets map[string]Budget `json:"budgets,omitempty"`

	// WarnOnly makes a timing miss on this runner in CI a warning, not a failure. The runner keeps
	// its own budgets (the defaults times the headroom, or its overlay); a missing scenario or
	// budget, the binary size and the base rule still fail.
	WarnOnly bool `json:"warn_only,omitempty"`
}

// runnerGOOS is the runner the overlay is looked up for; a test replaces it.
var runnerGOOS = runtime.GOOS

// Violation is one failed check, printed as "scenario: message".
type Violation struct {
	Scenario string
	Message  string
}

func (v Violation) String() string { return v.Scenario + ": " + v.Message }

// ReadBudgets loads and validates a budgets file.
func ReadBudgets(path string) (Budgets, error) {
	var b Budgets
	raw, err := os.ReadFile(path)
	if err != nil {
		return b, err
	}
	if err := json.Unmarshal(raw, &b); err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	if b.Runs < 1 || b.CIHeadroom < 1 {
		return b, fmt.Errorf("%s: need runs >= 1 and ci_headroom >= 1.0", path)
	}
	if b.BinaryBytes < 0 {
		return b, fmt.Errorf("%s: binary_bytes must be >= 0", path)
	}
	for _, name := range sortedKeys(b.Budgets) {
		if err := b.Budgets[name].validate(); err != nil {
			return b, fmt.Errorf("%s: %s: %w", path, name, err)
		}
	}
	if err := b.validateRunners(); err != nil {
		return b, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}

// validateRunners requires each overlay budget to name a scenario with a default budget and to use
// the same statistic as that default, with a positive ceiling.
func (b Budgets) validateRunners() error {
	for _, runner := range sortedKeys(b.Runners) {
		for _, name := range sortedKeys(b.Runners[runner].Budgets) {
			ov := b.Runners[runner].Budgets[name]
			def, ok := b.Budgets[name]
			switch {
			case !ok:
				return fmt.Errorf("%s: no default budget for this scenario", runnerKey(runner, name))
			case ov.validate() != nil:
				return fmt.Errorf("%s: %w", runnerKey(runner, name), ov.validate())
			case ov.Stat() != def.Stat():
				return fmt.Errorf("%s: uses %s, the default budget uses %s", runnerKey(runner, name), ov.Stat(), def.Stat())
			}
		}
	}
	return nil
}

// P95 is the nearest-rank 95th percentile: index ceil(0.95*n)-1 of the sorted samples.
func P95(samples []time.Duration) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), samples...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[(len(s)*95+99)/100-1]
}

// Check compares each scenario's p95 with its budget. Headroom multiplies the
// budget only when ci is true. Scenarios and budgets must match one to one.
func Check(results map[string][]time.Duration, b Budgets, ci bool) []Violation {
	var vs []Violation
	for _, name := range sortedKeys(results) {
		bud, ok := b.Budgets[name]
		if !ok {
			vs = append(vs, Violation{name, "no budget in perf-budgets.json"})
			continue
		}
		limit, overlay := limitFor(name, bud, b, ci)
		note := ""
		switch {
		case overlay:
			note = fmt.Sprintf(" (runner overlay %s, no CI headroom)", runnerGOOS)
		case ci:
			note = fmt.Sprintf(" (%dms x %.1f CI headroom)", bud.Ms(), b.CIHeadroom)
		}
		if p := bud.Of(results[name]); p > limit {
			vs = append(vs, Violation{name, fmt.Sprintf("%s %s > budget %s%s", bud.Stat(), ms(p), ms(limit), note)})
		}
	}
	for _, name := range sortedKeys(b.Budgets) {
		if _, ok := results[name]; !ok {
			vs = append(vs, Violation{name, "no scenario for this budget"})
		}
	}
	return vs
}

// ciOverlay is the running runner's overlay budget for the scenario, which applies only in CI.
func (b Budgets) ciOverlay(name string, ci bool) (Budget, bool) {
	if !ci {
		return Budget{}, false
	}
	o, ok := b.Runners[runnerGOOS].Budgets[name]
	return o, ok
}

// effective is the budget a run is judged by: the runner overlay in CI where there is one, else the
// scenario's default.
func (b Budgets) effective(name string, ci bool) Budget {
	if o, ok := b.ciOverlay(name, ci); ok {
		return o
	}
	return b.Budgets[name]
}

// limitFor is a budget's ceiling: headroom multiplies the default only when ci is true; a runner
// overlay (reported by the second result) is an absolute ceiling and gets no headroom.
func limitFor(name string, bud Budget, b Budgets, ci bool) (time.Duration, bool) {
	if o, ok := b.ciOverlay(name, ci); ok {
		return time.Duration(o.Ms()) * time.Millisecond, true
	}
	limit := time.Duration(bud.Ms()) * time.Millisecond
	if ci {
		limit = time.Duration(float64(limit) * b.CIHeadroom)
	}
	return limit, false
}

// OverBudget reports whether the statistic the scenario's budget bounds, taken of samples, is over
// its ceiling. A scenario with no budget is not over: Check reports that.
func OverBudget(name string, samples []time.Duration, b Budgets, ci bool) bool {
	bud, ok := b.Budgets[name]
	if !ok {
		return false
	}
	limit, _ := limitFor(name, bud, b, ci)
	return bud.Of(samples) > limit
}

// WithFirstMiss adds the first measurement's statistic to the violation of each re-measured
// scenario, so the log names both.
func WithFirstMiss(vs []Violation, first map[string]time.Duration, b Budgets) []Violation {
	out := make([]Violation, len(vs))
	for i, v := range vs {
		if p, ok := first[v.Scenario]; ok {
			v.Message += "; first measurement " + b.Budgets[v.Scenario].Stat() + " " + ms(p)
		}
		out[i] = v
	}
	return out
}

func ms(d time.Duration) string { return fmt.Sprintf("%.1fms", float64(d)/float64(time.Millisecond)) }

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// switchMessage is the violation for a scenario switched from p95 to median; CheckBaseApproved
// lets an owner's approval waive exactly this one.
const switchMessage = "statistic switched p95 → median"

// CheckBase fails when cur loosens base: a raised budget, binary_bytes or ci_headroom, fewer
// runs, a removed budget, or a scenario switched from p95 to median. A median never exceeds the
// p95 of the same samples, so a median bound is looser than a p95 bound of the same number and
// the switch cannot be shown to tighten anything: only a reviewed change to the base itself may
// make it. A switch from median to p95 is judged on the number like any other. Tightening and new
// scenarios pass.
func CheckBase(cur, base Budgets) []Violation {
	var vs []Violation
	for _, name := range sortedKeys(base.Budgets) {
		now, ok := cur.Budgets[name]
		old := base.Budgets[name]
		switch {
		case !ok:
			vs = append(vs, Violation{name, "budget removed"})
		case !old.IsMedian() && now.IsMedian():
			vs = append(vs, Violation{name, switchMessage})
		case now.Ms() > old.Ms():
			vs = append(vs, Violation{name, fmt.Sprintf("budget raised %dms → %dms", old.Ms(), now.Ms())})
		}
	}
	if cur.CIHeadroom > base.CIHeadroom {
		vs = append(vs, Violation{"ci_headroom", fmt.Sprintf("raised %.1f → %.1f", base.CIHeadroom, cur.CIHeadroom)})
	}
	if cur.Runs < base.Runs {
		vs = append(vs, Violation{"runs", fmt.Sprintf("lowered %d → %d", base.Runs, cur.Runs)})
	}
	return append(vs, checkBinaryBase(cur, base)...)
}

// CheckSize compares the size of the binary at path with max bytes, and returns the size.
func CheckSize(path string, max int64) ([]Violation, int64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, err
	}
	if fi.Size() > max {
		return []Violation{{"binary", fmt.Sprintf("%d bytes > budget %d bytes", fi.Size(), max)}}, fi.Size(), nil
	}
	return nil, fi.Size(), nil
}

// checkBinaryBase fails a size budget the base had that cur raised or removed.
func checkBinaryBase(cur, base Budgets) []Violation {
	switch {
	case base.BinaryBytes == 0:
		return nil
	case cur.BinaryBytes == 0:
		return []Violation{{"binary_bytes", "budget removed"}}
	case cur.BinaryBytes > base.BinaryBytes:
		return []Violation{{"binary_bytes", fmt.Sprintf("budget raised %d → %d bytes", base.BinaryBytes, cur.BinaryBytes)}}
	}
	return nil
}
