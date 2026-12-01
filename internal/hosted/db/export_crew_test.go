package db

import (
	"context"
	"fmt"

	"github.com/Exploded-views/yo-human/internal/hosted/bus"
)

// InboxPlan is SQLite's query plan for the inbox read, one line per plan row, for the test that
// pins its shape.
func (d *DB) InboxPlan(ctx context.Context) ([]string, error) {
	rows, err := d.sql.QueryContext(ctx, "EXPLAIN QUERY PLAN "+inboxQuery, inboxArgs(bus.InboxRead{Crew: "c", Reader: "r", Limit: 1}, 1)...)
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
