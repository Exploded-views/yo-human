package db

import (
	"context"
	"fmt"
	"time"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// InboxPlan is SQLite's query plan for the inbox read, one line per plan row, for the test that
// pins its shape.
func (d *DB) InboxPlan(ctx context.Context) ([]string, error) {
	return d.queryPlan(ctx, inboxQuery, inboxArgs(bus.InboxRead{Crew: "c", Reader: "r", Limit: 1}, 1)...)
}

// OverduePlan is SQLite's query plan for the due watcher's overdue read. Every argument is bound
// as "": SQLite may look at a bound value when it plans, so with 'open' bound the partial index is
// used even though the query text alone does not let it match.
func (d *DB) OverduePlan(ctx context.Context) ([]string, error) {
	args := overdueArgs(time.Time{}, time.Time{})
	for i := range args {
		args[i] = ""
	}
	return d.queryPlan(ctx, overdueQuery, args...)
}

// queryPlan runs EXPLAIN QUERY PLAN on query, one line per plan row.
func (d *DB) queryPlan(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := d.sql.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("%d<-%d %s", id, parent, detail))
	}
	return out, rows.Err()
}
