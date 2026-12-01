// Command perf runs each scenario several times and fails when its p95 wall
// time exceeds the budget in perf-budgets.json. CI=true applies the headroom. A noisy fsync-bound
// scenario opts in with median_ms instead of p95_ms: it is judged on the median of 31 runs after 3
// discarded warm-ups, and on a miss the raw sorted samples are printed.
//
// perf-budgets.json may hold a per-runner overlay ("runners", keyed by GOOS): in CI, on a GOOS with an
// entry, the entry's budget for a scenario replaces the default as an absolute ceiling, with no headroom.
//
// A runner entry with "warn_only": true makes a timing miss that survives the re-measure, in CI on that
// GOOS, a ::warning:: annotation (also written to $GITHUB_STEP_SUMMARY) and exit 0; every other failure stands.
//
// Each command scenario first runs once untimed, so cold caches do not count. A scenario whose p95
// (or median) is over budget is measured once more, from a fresh temp dir, after every scenario has been
// measured once and a 5s pause, so one runner stall cannot cover both measurements. It fails only
// if that is over budget too, so a one-off runner stall passes while a real regression fails
// both. Both p95s are printed, and appended to $GITHUB_STEP_SUMMARY when it is set.
//
// Exit codes: 0 within budget, 1 over budget, 2 usage or a scenario that could not run.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Scenario is a named measurement whose p95 is budgeted: a command whose wall time is taken, or,
// when Sample is set, a function that returns n timings itself (the hosted scenarios, which time
// one call against a seeded database rather than a process start).
type Scenario struct {
	Name   string
	Argv   []string
	Env    []string                             // extra environment for the timed command; $DIR becomes the temp dir
	Setup  func(dir string) error               // run once into the temp dir, before timing
	Exit   int                                  // the exit code the command is expected to return; zero unless it is a failure path
	Sample func(n int) ([]time.Duration, error) // when set, returns the n timings itself and Argv is not run
	Warmup int                                  // untimed runs before the timed ones; zero means one; the budgets file sets it (a median scenario gets medianWarmup)
}

// fixtureEnv is a fixture home, so a run reads neither the developer's config nor their state.
var fixtureEnv = []string{"HOME=$DIR", "XDG_CONFIG_HOME=$DIR/config", "XDG_STATE_HOME=$DIR/state", "YO_HUMAN_CONFIG="}

// notifyArgv is a notify call that sends nothing over the network: it is held, suppressed or refused.
func notifyArgv(rest ...string) []string {
	return append([]string{"dist/yo-human", "notify"}, rest...)
}

var scenarios = []Scenario{
	{Name: "version-startup", Argv: []string{"dist/yo-human", "version"}},
	{Name: "levels", Argv: []string{"dist/yo-human", "levels"}, Setup: levelsFixture, Env: fixtureEnv},
	{Name: "status", Argv: []string{"dist/yo-human", "status"}, Setup: levelsFixture, Env: fixtureEnv},
	// A call with no title is refused before the config is read.
	{Name: "notify-usage-error", Argv: notifyArgv("--level", "note"), Env: fixtureEnv, Exit: 64},
	// Inside a quiet window that never ends, a level that holds waits in the queue, with no network.
	{Name: "notify-held-local", Argv: notifyArgv("--level", "night", "--title", "perf", "--ask", "look"), Setup: heldFixture, Env: fixtureEnv},
	// A quieter repeat of an open incident is recorded and sends nothing.
	{Name: "notify-suppressed", Argv: notifyArgv("--level", "note", "--title", "perf", "--dedup-key", perfKey), Setup: suppressedFixture, Env: fixtureEnv},
	{Name: "hosted-post", Sample: hostedSample("post")},
	{Name: "hosted-revise", Sample: hostedSample("revise")},
	{Name: "hosted-answers-wake", Sample: hostedSample("wake")},
	// One nudge tick with one new event to read, over 100,000 older events: it reads only what is after its cursor.
	{Name: "hosted-nudge-tick", Sample: hostedSample("nudge")},
	// A fresh database, one approval posted, recorded and read, with no network: the whole command.
	// It fsyncs, so on a shared runner its p95 misses at random (65 to 131 ms against a 20 to 55 ms
	// norm). Its budget is a median of 31 runs after 3 warm-ups (median_ms in perf-budgets.json):
	// 25 ms, 50 ms in CI. A developer Mac's median is 18 to 21 ms, so a real 2x slowdown (about 38 ms)
	// fails locally. In CI it fails on macos-latest (median 37.6 ms, limit 50 ms). On ubuntu-latest
	// (median 17.7 ms) the limit is the linux runner overlay in perf-budgets.json (25 ms), not the
	// default times the headroom. The CI medians are recorded in docs/tdd/perf-median-red.txt and
	// docs/tdd/perf-runner-red.txt.
	{Name: "hosted-selfcheck", Argv: []string{"dist/yo-human-hosted", "selfcheck"}},
}

// remeasurePause is how long a run waits, once, before it re-measures the scenarios that missed.
const remeasurePause = 5 * time.Second

// pause is time.Sleep; a test replaces it.
var pause = time.Sleep

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, scenarios, os.Getenv("CI") == "true"))
}

func run(args []string, stdout, stderr io.Writer, scs []Scenario, ci bool) int {
	return runWith(args, stdout, stderr, scs, ci, measure)
}

// measureFunc takes n timings of a scenario. runWith takes it so a test can stand in for real processes.
type measureFunc func(s Scenario, n int) ([]time.Duration, error)

func runWith(args []string, stdout, stderr io.Writer, scs []Scenario, ci bool, measure measureFunc) int {
	fs := flag.NewFlagSet("perf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("budgets", "perf-budgets.json", "budgets file")
	binPath := fs.String("binary", "dist/yo-human", "the built binary whose size is budgeted")
	approvalsPath := fs.String("approvals", "perf-approvals.json", "owner approvals of a p95 to median switch and of a new runner overlay, read with --base-budgets; a missing file holds none")
	basePath := fs.String("base-budgets", "", "budgets file from the merge base; raising a budget or headroom, lowering runs, or removing a budget fails")
	if err := fs.Parse(args); err != nil {
		_, _ = fmt.Fprintln(stderr, "usage: perf [--budgets F] [--base-budgets F] [--binary F]")
		return 2
	}
	b, err := ReadBudgets(*path)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "perf:", err)
		return 2
	}
	var vs []Violation
	if *basePath != "" {
		if vs, err = checkAgainstBase(b, *basePath, *approvalsPath); err != nil {
			_, _ = fmt.Fprintln(stderr, "perf:", err)
			return 2
		}
	}
	sized, err := weigh(stdout, *binPath, b.BinaryBytes)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "perf: binary:", err)
		return 2
	}
	vs = append(vs, sized...)
	results, firstMiss, err := measureAll(stdout, stderr, scs, b, ci, measure)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "perf:", err)
		return 2
	}
	missed := WithFirstMiss(Check(results, b, ci), firstMiss, b)
	failed, warned := splitWarnOnly(missed, results, b, ci)
	vs = append(vs, failed...)
	for _, v := range vs {
		_, _ = fmt.Fprintln(stdout, v)
	}
	reportWarnings(stdout, stderr, warned, results, b, ci)
	printMedianSamples(stdout, missed, results, b)
	return exitCode(len(vs))
}

// exitCode is 1 when anything failed, else 0.
func exitCode(failures int) int {
	if failures > 0 {
		return 1
	}
	return 0
}

// splitWarnOnly separates the timing misses a warn-only runner reports as warnings from the
// violations that fail the run. Outside CI, or on a runner with no warn_only, every violation fails.
// Only a violation of a scenario that has both a budget and a result is a timing miss: a missing
// budget or scenario always fails.
func splitWarnOnly(vs []Violation, results map[string][]time.Duration, b Budgets, ci bool) (failed, warned []Violation) {
	if !ci || !b.Runners[runnerGOOS].WarnOnly {
		return vs, nil
	}
	for _, v := range vs {
		_, hasResult := results[v.Scenario]
		_, hasBudget := b.Budgets[v.Scenario]
		if hasResult && hasBudget {
			warned = append(warned, v)
		} else {
			failed = append(failed, v)
		}
	}
	return failed, warned
}

// reportWarnings prints a GitHub annotation for each warned scenario and adds the same text to
// $GITHUB_STEP_SUMMARY when it is set.
func reportWarnings(stdout, stderr io.Writer, warned []Violation, results map[string][]time.Duration, b Budgets, ci bool) {
	for _, v := range warned {
		bud := b.Budgets[v.Scenario]
		limit, _ := limitFor(v.Scenario, bud, b, ci)
		text := fmt.Sprintf("perf %s: %s %s over budget %s (warn-only on this runner)", v.Scenario, bud.Stat(), ms(bud.Of(results[v.Scenario])), ms(limit))
		_, _ = fmt.Fprintln(stdout, "::warning::"+text)
		if err := appendSummaryLine(os.Getenv("GITHUB_STEP_SUMMARY"), "- "+text); err != nil {
			_, _ = fmt.Fprintln(stderr, "perf: step summary:", err)
		}
	}
}

// appendSummaryLine adds one line to the file at path, which is $GITHUB_STEP_SUMMARY. An empty path writes nothing.
func appendSummaryLine(path, line string) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := fmt.Fprintln(f, line)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// checkAgainstBase is the --base-budgets check: cur may not loosen the base's budgets, and a
// statistic switch or a new runner overlay needs the owner's approval in the approvals file.
func checkAgainstBase(cur Budgets, basePath, approvalsPath string) ([]Violation, error) {
	base, err := ReadBudgets(basePath)
	if err != nil {
		return nil, err
	}
	f, err := readApprovalFile(approvalsPath)
	if err != nil {
		return nil, err
	}
	return append(CheckBaseApproved(cur, base, f.Approvals), CheckBaseRunners(cur, base, f.RunnerApprovals)...), nil
}

// printMedianSamples prints the raw sorted samples of each median scenario that missed, after the
// violations. A p95 scenario prints nothing more than it always did.
func printMedianSamples(stdout io.Writer, missed []Violation, results map[string][]time.Duration, b Budgets) {
	for _, v := range missed {
		if samples, ok := results[v.Scenario]; ok && b.Budgets[v.Scenario].IsMedian() {
			_, _ = fmt.Fprintln(stdout, SamplesLine(v.Scenario, samples))
		}
	}
}

// planFor is how many timed runs a scenario gets, and the scenario with its warm-up count: a median
// scenario runs medianRuns after medianWarmup discarded runs; any other keeps the file's runs and
// the default single warm-up.
func planFor(s Scenario, b Budgets) (Scenario, int) {
	if b.Budgets[s.Name].IsMedian() {
		s.Warmup = medianWarmup
		return s, medianRuns
	}
	return s, b.Runs
}

// measureAll measures every scenario once, in order. It then pauses once and re-measures each one
// that missed, in the same order: a miss must reproduce, and the pause keeps one runner stall from
// covering both measurements. It returns the samples each scenario is judged by plus the first p95
// of each re-measured one.
func measureAll(stdout, stderr io.Writer, scs []Scenario, b Budgets, ci bool, measure measureFunc) (map[string][]time.Duration, map[string]time.Duration, error) {
	results := map[string][]time.Duration{}
	firstMiss := map[string]time.Duration{}
	var missed []Scenario
	for _, s := range scs {
		bud := b.Budgets[s.Name]
		planned, n := planFor(s, b)
		samples, err := measure(planned, n)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		_, _ = fmt.Fprintf(stdout, "%s: %s %s, budget %dms (ci=%t)\n", s.Name, bud.Stat(), ms(bud.Of(samples)), b.effective(s.Name, ci).Ms(), ci)
		results[s.Name] = samples
		if OverBudget(s.Name, samples, b, ci) {
			firstMiss[s.Name] = bud.Of(samples)
			missed = append(missed, s)
		}
	}
	if len(missed) == 0 {
		return results, firstMiss, nil
	}
	_, _ = fmt.Fprintf(stdout, "re-measuring %d over-budget scenario(s) after a %s pause\n", len(missed), remeasurePause)
	pause(remeasurePause)
	for _, s := range missed {
		bud := b.effective(s.Name, ci)
		planned, n := planFor(s, b)
		samples, err := measure(planned, n)
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", s.Name, err)
		}
		again := OverBudget(s.Name, samples, b, ci)
		_, _ = fmt.Fprintf(stdout, "%s: over budget, re-measured: %s %s (%s)\n", s.Name, bud.Stat(), ms(bud.Of(samples)), remeasureVerdict(again))
		if err := appendSummary(os.Getenv("GITHUB_STEP_SUMMARY"), s.Name, bud, firstMiss[s.Name], bud.Of(samples), again, ci && b.Runners[runnerGOOS].WarnOnly); err != nil {
			_, _ = fmt.Fprintln(stderr, "perf: step summary:", err)
		}
		results[s.Name] = samples
	}
	return results, firstMiss, nil
}

func remeasureVerdict(stillOver bool) string {
	if stillOver {
		return "still over budget"
	}
	return "passes; the first miss was probably a runner stall"
}

// appendSummary adds one Markdown line about a re-measured scenario to the file at path, which is
// $GITHUB_STEP_SUMMARY. An empty path writes nothing. On a warn-only runner a miss that stands is
// a warning, not a failure.
func appendSummary(path, name string, bud Budget, first, second time.Duration, stillOver, warnOnly bool) error {
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	outcome := "passed on the re-measure; the first miss was probably a runner stall"
	switch {
	case stillOver && warnOnly:
		outcome = "warned: over budget on the re-measure too"
	case stillOver:
		outcome = "FAILED: over budget on the re-measure too"
	}
	_, werr := fmt.Fprintf(f, "- perf `%s`: first %s %s, re-measured %s %s, budget %dms: %s\n", name, bud.Stat(), ms(first), bud.Stat(), ms(second), bud.Ms(), outcome)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// weigh checks the binary at path against a size budget of max bytes, printing its size; with no
// budget (zero) it checks nothing.
func weigh(stdout io.Writer, path string, max int64) ([]Violation, error) {
	if max == 0 {
		return nil, nil
	}
	vs, size, err := CheckSize(path, max)
	if err == nil {
		_, _ = fmt.Fprintf(stdout, "binary: %d bytes, budget %d bytes\n", size, max)
	}
	return vs, err
}

// exitedAs reports whether a finished command ended with the exit code want (zero: no error).
func exitedAs(err error, want int) bool {
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode() == want
	}
	return err == nil && want == 0
}

// measure runs the scenario n times and returns each run's wall time, start to Wait. Setup runs
// once, into a fresh temp dir that is removed afterwards, then the untimed warm-up runs (one, or
// s.Warmup; each must exit as expected), then the timed runs; the dir stands in for $DIR in Env.
func measure(s Scenario, n int) (samples []time.Duration, err error) {
	if s.Sample != nil {
		return s.Sample(n)
	}
	dir, err := os.MkdirTemp("", "perf-"+s.Name+"-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if s.Setup != nil {
		if err := s.Setup(dir); err != nil {
			return nil, fmt.Errorf("setup: %w", err)
		}
	}
	env := os.Environ()
	for _, e := range s.Env {
		env = append(env, strings.ReplaceAll(e, "$DIR", dir))
	}
	// The first warm runs are warm-ups: each must exit as expected, but is not kept.
	warm := max(1, s.Warmup)
	samples = make([]time.Duration, 0, n)
	for i := 0; i < warm+n; i++ {
		d, err := timeOnce(s, env)
		if err != nil {
			if i < warm {
				err = fmt.Errorf("warm-up: %w", err)
			}
			return nil, err
		}
		if i >= warm {
			samples = append(samples, d)
		}
	}
	return samples, nil
}

// timeOnce runs the scenario's command once and returns its wall time, start to Wait.
func timeOnce(s Scenario, env []string) (time.Duration, error) {
	cmd := exec.Command(s.Argv[0], s.Argv[1:]...) //nolint:gosec // argv comes from the scenarios slice
	cmd.Env = env
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	if err := cmd.Wait(); !exitedAs(err, s.Exit) {
		if err == nil {
			err = fmt.Errorf("exited 0, want exit code %d", s.Exit)
		}
		return 0, err
	}
	return time.Since(start), nil
}
