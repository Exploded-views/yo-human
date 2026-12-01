package main

// Approval is one owner-approved switch of a scenario's statistic, read from perf-approvals.json.
type Approval struct {
	Scenario   string `json:"scenario"`
	From       string `json:"from"`
	To         string `json:"to"`
	BudgetMs   int    `json:"budget_ms"`
	OwnerWords string `json:"owner_words"`
	Date       string `json:"date"`
}

// ReadApprovals loads an approvals file. (stub)
func ReadApprovals(path string) ([]Approval, error) { return nil, nil }

// CheckBaseApproved is CheckBase with owner approvals. (stub: ignores them)
func CheckBaseApproved(cur, base Budgets, approvals []Approval) []Violation {
	return CheckBase(cur, base)
}
