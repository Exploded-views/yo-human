package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"strings"
	"time"
)

// Approval is one owner-approved switch of a scenario's statistic from p95 to median, read from
// perf-approvals.json. Entries are added only with the owner's words quoted verbatim in
// OwnerWords and the date they were given, and are reviewed like any budget change. An entry
// allows exactly one switch: that scenario, those two statistics, the base's p95 (from_ms) and the
// new budget. Once the base budgets already have the median the entry is inert, and it never
// applies to a base whose p95 is not from_ms.
type Approval struct {
	Scenario   string `json:"scenario"`
	From       string `json:"from"`
	FromMs     int    `json:"from_ms"`
	To         string `json:"to"`
	BudgetMs   int    `json:"budget_ms"`
	OwnerWords string `json:"owner_words"`
	Date       string `json:"date"`
}

// ReadApprovals loads an approvals file. A missing file holds no approvals.
func ReadApprovals(path string) ([]Approval, error) {
	f, err := readApprovalFile(path)
	return f.Approvals, err
}

// approvalFile is perf-approvals.json: statistic switches, and new per-runner overlays.
type approvalFile struct {
	Approvals       []Approval       `json:"approvals"`
	RunnerApprovals []RunnerApproval `json:"runner_approvals"`
}

func readApprovalFile(path string) (approvalFile, error) {
	var f approvalFile
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// allows reports whether the entry approves switching scenario from the base's p95 of fromMs to a
// median budget of ms: it names that scenario, p95 to median, that base value and that budget, and
// carries the owner's words and a date. Binding the base value makes the entry one-shot: the base
// can only return to a p95 of from_ms through a refused raise.
func (a Approval) allows(scenario string, fromMs, ms int) bool {
	if _, err := time.Parse("2006-01-02", a.Date); err != nil {
		return false
	}
	return a.Scenario == scenario && a.From == "p95" && a.FromMs == fromMs && a.To == "median" && a.BudgetMs == ms &&
		strings.TrimSpace(a.OwnerWords) != ""
}

func approved(approvals []Approval, scenario string, fromMs, ms int) bool {
	for _, a := range approvals {
		if a.allows(scenario, fromMs, ms) {
			return true
		}
	}
	return false
}

// CheckBaseApproved is CheckBase, except that a p95 to median switch an approval allows is not a
// violation.
func CheckBaseApproved(cur, base Budgets, approvals []Approval) []Violation {
	var vs []Violation
	for _, v := range CheckBase(cur, base) {
		if v.Message == switchMessage && approved(approvals, v.Scenario, base.Budgets[v.Scenario].P95Ms, cur.Budgets[v.Scenario].MedianMs) {
			continue
		}
		vs = append(vs, v)
	}
	return vs
}

// RunnerApproval is the owner's approval of a new per-runner overlay (see Budgets.Runners).
type RunnerApproval struct {
	Runner     string                    `json:"runner"`
	Item       string                    `json:"item"`
	OwnerWords string                    `json:"owner_words"`
	Date       string                    `json:"date"`
	Scenarios  map[string]RunnerApproved `json:"scenarios,omitempty"`
	WarnOnly   bool                      `json:"warn_only,omitempty"`

	// Source says where the budgets come from. It is documentation: no check reads it.
	Source string `json:"source,omitempty"`
}

// RunnerApproved is one scenario of a RunnerApproval: the base's effective CI ceiling and the new budget.
type RunnerApproved struct {
	FromMs   int `json:"from_ms"`
	BudgetMs int `json:"budget_ms"`
}

// ReadRunnerApprovals loads the runner approvals of an approvals file. A missing file holds none.
func ReadRunnerApprovals(path string) ([]RunnerApproval, error) {
	f, err := readApprovalFile(path)
	return f.RunnerApprovals, err
}

// allows reports whether the entry approves a new overlay budget of ms for scenario on runner,
// where fromMs is the base's effective CI ceiling for it: it names that runner, scenario, ceiling and
// budget, and carries the item, the owner's words and a date. Binding the ceiling makes the entry
// one-shot, and it is never consulted once the base has the overlay.
func (a RunnerApproval) allows(runner, scenario string, fromMs, ms int) bool {
	if _, err := time.Parse("2006-01-02", a.Date); err != nil {
		return false
	}
	return a.Runner == runner && a.Scenarios[scenario] == RunnerApproved{FromMs: fromMs, BudgetMs: ms} &&
		strings.TrimSpace(a.Item) != "" && strings.TrimSpace(a.OwnerWords) != ""
}

func runnerApproved(approvals []RunnerApproval, runner, scenario string, fromMs, ms int) bool {
	for _, a := range approvals {
		if a.allows(runner, scenario, fromMs, ms) {
			return true
		}
	}
	return false
}

// CheckBaseRunners judges the runner overlays of cur against base. The effective CI ceiling of a
// scenario on a runner is the overlay value if there is one, else its default times the headroom.
// An overlay value that rises, or an entry that is removed, fails whatever the approvals say. A new
// overlay entry (a new runner, or a new scenario in one) fails unless an approval binds it exactly.
// A lowered overlay passes.
func CheckBaseRunners(cur, base Budgets, approvals []RunnerApproval) []Violation {
	vs := append(checkOverlaysKept(cur, base), checkOverlaysAdded(cur, base, approvals)...)
	return append(vs, checkWarnOnlyAdded(cur, base, approvals)...)
}

// The owner's decision "perf a" of 2026-12-01: the one approval that allows a runner to go warn-only.
const (
	warnOnlyWords = "perf a"
	warnOnlyDate  = "2026-12-01"

	// warnOnlyRunner is the only runner "perf a" speaks for: warn_only on any other GOOS can never be
	// approved by it.
	warnOnlyRunner = "darwin"
)

// allowsWarnOnly reports whether the entry approves making runner warn-only: it names that runner
// with warn_only true and carries the owner's exact words and date. Only darwin can be approved. It
// has no item and binds no scenario.
func (a RunnerApproval) allowsWarnOnly(runner string) bool {
	return runner == warnOnlyRunner && a.Runner == warnOnlyRunner && a.WarnOnly && len(a.Scenarios) == 0 &&
		strings.TrimSpace(a.OwnerWords) == warnOnlyWords && a.Date == warnOnlyDate
}

// checkWarnOnlyAdded fails a runner whose warn_only went from false or absent to true, unless an
// approval binds it. True to false is a tightening and needs none; once the base has warn_only the
// approval is inert.
func checkWarnOnlyAdded(cur, base Budgets, approvals []RunnerApproval) []Violation {
	var vs []Violation
	for _, runner := range sortedKeys(cur.Runners) {
		if !cur.Runners[runner].WarnOnly || base.Runners[runner].WarnOnly {
			continue
		}
		allowed := false
		for _, a := range approvals {
			allowed = allowed || a.allowsWarnOnly(runner)
		}
		if !allowed {
			vs = append(vs, Violation{runnerKey(runner, "warn_only"), "warn_only added: timing misses on this runner would stop failing; needs the owner's approval in perf-approvals.json"})
		}
	}
	return vs
}

// checkOverlaysKept fails a base overlay entry that cur removed, raised or switched to the median.
func checkOverlaysKept(cur, base Budgets) []Violation {
	var vs []Violation
	for _, runner := range sortedKeys(base.Runners) {
		for _, name := range sortedKeys(base.Runners[runner].Budgets) {
			old := base.Runners[runner].Budgets[name]
			now, ok := cur.Runners[runner].Budgets[name]
			switch {
			case !ok:
				vs = append(vs, Violation{runnerKey(runner, name), "runner budget removed"})
			case !old.IsMedian() && now.IsMedian():
				// A median never exceeds the p95 of the same samples, so this loosens the ceiling at the
				// same number. No approval waives it: it takes two reviewed steps.
				vs = append(vs, Violation{runnerKey(runner, name), "runner statistic switched p95 → median"})
			case now.Ms() > old.Ms():
				vs = append(vs, Violation{runnerKey(runner, name), fmt.Sprintf("runner budget raised %dms → %dms", old.Ms(), now.Ms())})
			}
		}
	}
	return vs
}

// checkOverlaysAdded fails an overlay entry of cur that the base lacks and no approval binds exactly.
func checkOverlaysAdded(cur, base Budgets, approvals []RunnerApproval) []Violation {
	var vs []Violation
	for _, runner := range sortedKeys(cur.Runners) {
		for _, name := range sortedKeys(cur.Runners[runner].Budgets) {
			if _, had := base.Runners[runner].Budgets[name]; had {
				continue
			}
			now := cur.Runners[runner].Budgets[name]
			from := int(math.Round(float64(base.Budgets[name].Ms()) * base.CIHeadroom))
			if runnerApproved(approvals, runner, name, from, now.Ms()) {
				continue
			}
			ceiling := "the base has no budget for this scenario"
			if _, ok := base.Budgets[name]; ok {
				ceiling = fmt.Sprintf("the base's CI ceiling is %dms", from)
			}
			vs = append(vs, Violation{runnerKey(runner, name), fmt.Sprintf("runner overlay added (%dms, %s): needs the owner's approval in perf-approvals.json", now.Ms(), ceiling)})
		}
	}
	return vs
}

func runnerKey(runner, scenario string) string { return "runners." + runner + "." + scenario }
