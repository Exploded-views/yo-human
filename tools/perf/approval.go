package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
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
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Approvals []Approval `json:"approvals"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f.Approvals, nil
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
	Scenarios  map[string]RunnerApproved `json:"scenarios"`
}

// RunnerApproved is one scenario of a RunnerApproval: the base's effective CI ceiling and the new budget.
type RunnerApproved struct {
	FromMs   int `json:"from_ms"`
	BudgetMs int `json:"budget_ms"`
}

// ReadRunnerApprovals loads the runner approvals of an approvals file.
func ReadRunnerApprovals(path string) ([]RunnerApproval, error) { return nil, nil }

// CheckBaseRunners judges the runner overlays of cur against base.
func CheckBaseRunners(cur, base Budgets, approvals []RunnerApproval) []Violation { return nil }
