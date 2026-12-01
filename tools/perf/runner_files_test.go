package main

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The repository's own files: the base is the committed budgets without the runner overlay (what
// origin/main holds before this change), and the committed approvals must allow exactly this change.
func TestTheCommittedOverlayPassesTheBaseRuleWithTheCommittedApproval(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 3 || approvals[0].Runner != "linux" || approvals[0].Item != linuxApproval.Item ||
		approvals[0].OwnerWords != linuxApproval.OwnerWords || approvals[0].Date != linuxApproval.Date {
		t.Fatalf("runner approvals = %+v, want the owner's two linux ones, then the darwin warn_only one", approvals)
	}
	if vs := CheckBaseRunners(cur, base, approvals); len(vs) != 0 {
		t.Errorf("committed files: got %v, want none", runnerViolations(vs))
	}
	if vs := CheckBaseRunners(cur, base, nil); len(vs) != 12 {
		t.Errorf("without the approvals: got %d violations, want 12 (11 overlays and warn_only)", len(vs))
	}
	if vs := CheckBaseRunners(cur, base, approvals[:2]); len(vs) != 1 {
		t.Errorf("with only the linux approvals: got %v, want the darwin warn_only refused", runnerViolations(vs))
	}
}

const numbersOK = "perf numbers ok"

// The three scenarios the owner approved above the 1.4x rule: each is bound by the second linux
// entry alone, and the first entry does not cover them.
var numbersScenarios = []string{"hosted-answers-wake", "notify-held-local", "notify-suppressed"}

func TestTheFirstLinuxApprovalAloneRefusesTheThreeNumbersScenarios(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 3 {
		t.Fatalf("runner approvals = %+v, want three", approvals)
	}
	vs := CheckBaseRunners(cur, base, []RunnerApproval{approvals[0], approvals[2]})
	if len(vs) != 3 {
		t.Fatalf("got %v, want exactly the three scenarios refused", runnerViolations(vs))
	}
	for i, name := range numbersScenarios {
		if vs[i].Scenario != "runners.linux."+name {
			t.Errorf("violation %d = %v, want runners.linux.%s", i, vs[i], name)
		}
	}
}

func TestANumbersApprovalWithAnotherBudgetIsRefused(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 3 {
		t.Fatalf("runner approvals = %+v, want three", approvals)
	}
	loose := approvals[1]
	loose.Scenarios = map[string]RunnerApproved{}
	for k, v := range approvals[1].Scenarios {
		loose.Scenarios[k] = v
	}
	loose.Scenarios["notify-held-local"] = RunnerApproved{FromMs: 60, BudgetMs: 12}
	vs := CheckBaseRunners(cur, base, []RunnerApproval{approvals[0], loose, approvals[2]})
	if len(vs) != 1 || vs[0].Scenario != "runners.linux.notify-held-local" {
		t.Errorf("budget_ms 12 against an overlay of 11: got %v, want only notify-held-local refused", runnerViolations(vs))
	}
}

func TestTheCommittedWarnOnlyApprovalIsTheOwnersPerfA(t *testing.T) {
	_, _, approvals := committedChange(t)
	if len(approvals) != 3 {
		t.Fatalf("runner approvals = %+v, want three", approvals)
	}
	if a := approvals[2]; a.Runner != "darwin" || !a.WarnOnly || a.OwnerWords != "perf a" || a.Date != "2026-12-01" || a.Item != "" || len(a.Scenarios) != 0 {
		t.Errorf("third runner approval = %+v, want exactly darwin, warn_only, \"perf a\", 2026-12-01, no item", a)
	}
	if approvals[2].Source != "" {
		t.Errorf("darwin source = %q, want none", approvals[2].Source)
	}
}

func TestTheCommittedLinuxApprovalsNameTheirSourceAndTheOwnersWords(t *testing.T) {
	_, _, approvals := committedChange(t)
	if len(approvals) != 3 {
		t.Fatalf("runner approvals = %+v, want three", approvals)
	}
	const source = "21 attempts of the perf (ubuntu-26.04) job on bb4c298, ci run 46727112280, attempts 1-21"
	if approvals[0].Source != source || approvals[1].Source != source {
		t.Errorf("sources = %q and %q, want the ubuntu-26.04 measurements on both linux entries", approvals[0].Source, approvals[1].Source)
	}
	if b := approvals[1]; b.Runner != "linux" || b.OwnerWords != numbersOK || b.Item != "linux budgets above the 1.4x rule" || b.Date != "2026-12-01" || len(b.Scenarios) != 3 {
		t.Errorf("second runner approval = %+v, want linux, %q, item \"linux budgets above the 1.4x rule\", 2026-12-01, three scenarios", b, numbersOK)
	}
}

// The source is documentation: an approval with another source, or none, still allows the same change.
func TestTheSourceBindsNothing(t *testing.T) {
	cur, base := overlayed(2.0, newLinux), overlayed(2.0, nil)
	for _, src := range []string{"", "anything at all"} {
		a := linuxApproval
		a.Source = src
		if vs := CheckBaseRunners(cur, base, []RunnerApproval{a}); len(vs) != 0 {
			t.Errorf("source %q: got %v, want none", src, runnerViolations(vs))
		}
	}
}

func committedChange(t *testing.T) (cur, base Budgets, approvals []RunnerApproval) {
	t.Helper()
	cur, err := ReadBudgets("../../perf-budgets.json")
	if err != nil {
		t.Fatal(err)
	}
	base = cur
	base.Runners = nil
	approvals, err = ReadRunnerApprovals("../../perf-approvals.json")
	if err != nil {
		t.Fatal(err)
	}
	return cur, base, approvals
}

func TestTheCommittedApprovalBindsEachBaseCeilingAndNewBudget(t *testing.T) {
	cur, base, approvals := committedChange(t)
	if len(approvals) != 3 {
		t.Fatalf("runner approvals = %+v, want three", approvals)
	}
	for name, ov := range cur.Runners["linux"].Budgets {
		from := int(math.Round(float64(base.Budgets[name].Ms()) * base.CIHeadroom))
		bound := 0
		for _, a := range approvals[:2] {
			if got, ok := a.Scenarios[name]; ok {
				bound++
				if got.FromMs != from || got.BudgetMs != ov.Ms() {
					t.Errorf("%s: approval %+v, want from_ms %d and budget_ms %d", name, got, from, ov.Ms())
				}
			}
		}
		if bound != 1 {
			t.Errorf("%s is bound by %d linux entries, want exactly one", name, bound)
		}
	}
}

func TestRunChecksRunnerOverlaysAgainstTheBase(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cur := write("cur.json", `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}, "runners": {"linux": {"budgets": {"x": {"p95_ms": 5}}}}}`)
	base := write("base.json", `{"runs": 3, "ci_headroom": 2.0, "budgets": {"x": {"p95_ms": 10}}}`)
	with := write("with.json", `{"runner_approvals": [{"runner": "linux", "item": "perf per runner ok", "owner_words": "2 ok and ok", "date": "2026-12-01", "scenarios": {"x": {"from_ms": 20, "budget_ms": 5}}}]}`)
	measureX := func(Scenario, int) ([]time.Duration, error) { return []time.Duration{dur(1)}, nil }
	go1 := func(approvals string) (int, string) {
		var out, errb strings.Builder
		code := runWith([]string{"--budgets", cur, "--base-budgets", base, "--approvals", approvals}, &out, &errb, []Scenario{{Name: "x"}}, false, measureX)
		return code, out.String()
	}
	if code, out := go1(with); code != 0 {
		t.Errorf("approved overlay: exit %d, stdout %q; want 0", code, out)
	}
	if code, out := go1(filepath.Join(dir, "missing.json")); code != 1 || !strings.Contains(out, "runner overlay added") {
		t.Errorf("no approvals file: exit %d, stdout %q; want 1 naming the added overlay", code, out)
	}
}
