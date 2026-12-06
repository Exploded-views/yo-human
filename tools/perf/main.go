// Command perf runs each scenario several times and fails when its p95 wall
// time exceeds the budget in perf-budgets.json. CI=true applies the headroom. A noisy fsync-bound
// scenario opts in with median_ms instead of p95_ms: it is judged on the median of 31 runs after 3
// discarded warm-ups, and on a miss the raw sorted samples are printed.
//
// perf-budgets.json may hold a per-runner overlay ("runners", keyed by GOOS): in CI, on a GOOS with an
// entry, the entry's budget for a scenario replaces the default as an absolute ceiling, with no headroom.
//
// A runner entry with "warn_only": true makes a timing miss that survives every re-measure, in CI on that
// GOOS, a ::warning:: annotation (also written to $GITHUB_STEP_SUMMARY) and exit 0; every other failure stands.
//
// Each command scenario first runs once untimed, so cold caches do not count. A scenario whose p95
// (or median) is over budget is re-measured, from a fresh temp dir, up to 2 times (remeasureTimes),
// after every scenario has been measured once and with a 5s pause before each re-measure, so one
// runner stall cannot cover them all. It passes as soon as one re-measure is within budget, and fails
// only if all 3 measurements (the first and both re-measures) are over budget, so a runner stall passes while a real regression fails every
// measurement. The first value and every re-measure value are printed, and one line per scenario is
// appended to $GITHUB_STEP_SUMMARY when it is set. The budgets are the same: this is more evidence
// before a fail, not a looser limit.
//
// Each over-budget measurement is followed by a line with its 3 slowest samples and a disk probe: a
// 4 KiB write and fsync in the temp dir, so a runner's disk stall can be told from a slow code path.
// On macOS Go's Sync is a full flush (F_FULLFSYNC), so darwin probe values run higher than Linux's;
// read them separately.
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
	results, history, err := measureAll(stdout, stderr, scs, b, ci, measure)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "perf:", err)
		return 2
	}
	missed := WithMeasurements(Check(results, b, ci), history, b)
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
