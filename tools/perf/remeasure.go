package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// remeasureTimes is how many times a scenario that missed is re-measured. It fails only if every
// re-measure is over budget too; one within budget passes it and ends its re-measuring (#106).
const remeasureTimes = 2

// remeasurePause is how long a run waits before each round of re-measures.
const remeasurePause = 5 * time.Second

// pause is time.Sleep; a test replaces it.
var pause = time.Sleep

// measureAll measures every scenario once, in order. It then re-measures the ones that missed, in
// rounds: each round pauses once, then re-measures, in order, each scenario still over budget. A
// scenario that passes a re-measure drops out; one still over after remeasureTimes fails. It returns
// the samples each scenario is judged by plus, for each scenario that missed, its statistic from the
// first measurement and then from each re-measure. After each over-budget measurement it prints the 3
// slowest samples and a disk probe line, and keeps the probe results for the step summary.
func measureAll(stdout, stderr io.Writer, scs []Scenario, b Budgets, ci bool, measure measureFunc) (map[string][]time.Duration, map[string][]time.Duration, error) {
	r := &remeasurer{stdout: stdout, stderr: stderr, b: b, ci: ci, measure: measure,
		results: map[string][]time.Duration{}, history: map[string][]time.Duration{}, probes: map[string][]string{}}
	var missed []Scenario
	for _, s := range scs {
		bud := b.Budgets[s.Name]
		planned, n := planFor(s, b)
		samples, err := measure(planned, n)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		_, _ = fmt.Fprintf(stdout, "%s: %s %s, budget %dms (ci=%t)\n", s.Name, bud.Stat(), ms(bud.Of(samples)), b.effective(s.Name, ci).Ms(), ci)
		r.results[s.Name] = samples
		if OverBudget(s.Name, samples, b, ci) {
			r.diagnose(s.Name, samples)
			r.history[s.Name] = []time.Duration{bud.Of(samples)}
			missed = append(missed, s)
		}
	}
	if err := r.run(missed); err != nil {
		return nil, nil, err
	}
	return r.results, r.history, nil
}

// remeasurer carries what the re-measure rounds share.
type remeasurer struct {
	stdout, stderr io.Writer
	b              Budgets
	ci             bool
	measure        measureFunc
	results        map[string][]time.Duration
	history        map[string][]time.Duration
	probes         map[string][]string // each over-budget measurement's disk probe result, per scenario
}

func (r *remeasurer) run(missed []Scenario) error {
	for i := 1; i <= remeasureTimes && len(missed) > 0; i++ {
		_, _ = fmt.Fprintf(r.stdout, "re-measuring %d over-budget scenario(s) after a %s pause\n", len(missed), remeasurePause)
		pause(remeasurePause)
		var still []Scenario
		for _, s := range missed {
			over, err := r.once(s, i)
			if err != nil {
				return err
			}
			if over {
				still = append(still, s)
			} else {
				r.summarize(s, false)
			}
		}
		missed = still
	}
	for _, s := range missed {
		r.summarize(s, true)
	}
	return nil
}

// once is re-measure i of s. It reports whether s is still over budget.
func (r *remeasurer) once(s Scenario, i int) (bool, error) {
	bud := r.b.effective(s.Name, r.ci)
	planned, n := planFor(s, r.b)
	samples, err := r.measure(planned, n)
	if err != nil {
		return false, fmt.Errorf("%s: %w", s.Name, err)
	}
	over := OverBudget(s.Name, samples, r.b, r.ci)
	v := bud.Of(samples)
	_, _ = fmt.Fprintf(r.stdout, "%s: over budget, re-measure %d/%d: %s %s (%s)\n", s.Name, i, remeasureTimes, bud.Stat(), ms(v), remeasureVerdict(over))
	if over {
		r.diagnose(s.Name, samples)
	}
	r.history[s.Name] = append(r.history[s.Name], v)
	r.results[s.Name] = samples
	return over, nil
}

// diagnose prints the slowest samples and a disk probe for an over-budget measurement of name, and
// records the probe result for the step summary. A probe error is reported, never fatal.
func (r *remeasurer) diagnose(name string, samples []time.Duration) {
	line, res := probeLine(name, samples)
	_, _ = fmt.Fprintln(r.stdout, line)
	r.probes[name] = append(r.probes[name], res)
}

func (r *remeasurer) summarize(s Scenario, stillOver bool) {
	h := r.history[s.Name]
	warnOnly := r.ci && r.b.Runners[runnerGOOS].WarnOnly
	if err := appendSummary(os.Getenv("GITHUB_STEP_SUMMARY"), s.Name, r.b.effective(s.Name, r.ci), h[0], h[1:], r.probes[s.Name], stillOver, warnOnly); err != nil {
		_, _ = fmt.Fprintln(r.stderr, "perf: step summary:", err)
	}
}

func remeasureVerdict(stillOver bool) string {
	if stillOver {
		return "still over budget"
	}
	return "passes; the first miss was probably a runner stall"
}

// msList is the durations as "1.0ms, 2.0ms".
func msList(ds []time.Duration) string {
	parts := make([]string, len(ds))
	for i, d := range ds {
		parts[i] = ms(d)
	}
	return strings.Join(parts, ", ")
}

// appendSummary adds one Markdown line about a re-measured scenario to the file at path, which is
// $GITHUB_STEP_SUMMARY: the first value, every re-measure value, and the outcome. An empty path
// writes nothing. On a warn-only runner a miss that stands is a warning, not a failure. The line ends
// with "; disk probes P1, P2, ..." naming each over-budget measurement's disk probe, when there are any.
func appendSummary(path, name string, bud Budget, first time.Duration, again []time.Duration, probes []string, stillOver, warnOnly bool) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	outcome := fmt.Sprintf("passed on re-measure %d of %d; the first miss was probably a runner stall", len(again), remeasureTimes)
	switch {
	case stillOver && warnOnly:
		outcome = fmt.Sprintf("warned: over budget on all %d re-measures too", remeasureTimes)
	case stillOver:
		outcome = fmt.Sprintf("FAILED: over budget on all %d re-measures too", remeasureTimes)
	}
	if len(probes) > 0 {
		outcome += "; disk probes " + strings.Join(probes, ", ")
	}
	_, werr := fmt.Fprintf(f, "- perf `%s`: first %s %s, re-measures %s %s, budget %dms: %s\n", name, bud.Stat(), ms(first), bud.Stat(), msList(again), bud.Ms(), outcome)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// WithMeasurements adds the first measurement's statistic and each re-measure's to the violation of
// each re-measured scenario, so the log names every value.
func WithMeasurements(vs []Violation, history map[string][]time.Duration, b Budgets) []Violation {
	out := make([]Violation, len(vs))
	for i, v := range vs {
		if h := history[v.Scenario]; len(h) > 0 {
			stat := b.Budgets[v.Scenario].Stat()
			v.Message += "; first measurement " + stat + " " + ms(h[0])
			if len(h) > 1 {
				v.Message += "; re-measures " + stat + " " + msList(h[1:])
			}
		}
		out[i] = v
	}
	return out
}
