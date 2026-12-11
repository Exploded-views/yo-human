package db

import (
	"context"
	"fmt"
	"strings"
)

// CrewPlans is SQLite's query plan for each crew read, by name, one line per plan row, for the test
// that pins every read to an index seek. Each read's SQL is a package-level const in crew.go; the
// placeholders are left unbound (NULL), which does not change the plan's shape.
func (d *DB) CrewPlans(ctx context.Context) (map[string][]string, error) {
	queries := map[string]string{
		"latest":     crewLatestQuery,
		"at":         crewAtQuery,
		"setState":   crewSetStateQuery,
		"replyCount": crewReplyCountQuery,
		"replies":    crewRepliesQuery,
		"byScope":    crewByScopeQuery,
		"lastSeq":    crewLastSeqQuery,
		"inboxScan":  inboxScanQuery,
		"inbox":      inboxQuery,
	}
	out := make(map[string][]string, len(queries))
	for name, q := range queries {
		args := make([]any, strings.Count(q, "?"))
		rows, err := d.sql.QueryContext(ctx, "EXPLAIN QUERY PLAN "+q, args...)
		if err != nil {
			return nil, fmt.Errorf("plan of %s: %w", name, err)
		}
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				_ = rows.Close()
				return nil, err
			}
			out[name] = append(out[name], fmt.Sprintf("%d<-%d %s", id, parent, detail))
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}
