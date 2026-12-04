package store

import (
	"context"
	"fmt"
	"time"
)

// keepRequests is how long request counts stay in the database.
const keepRequests = 48 * time.Hour

// AddRequests adds counts, by function name, to the hour that holds at.
// Names Yōkify has no function for are skipped. Counts older than two days
// are deleted on the way.
func (s *Store) AddRequests(ctx context.Context, at time.Time, counts map[string]int64) error {
	hour := at.Truncate(time.Hour)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("add requests: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for name, n := range counts {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO request_counts (function_id, hour, requests)
			 SELECT id, ?, ? FROM functions WHERE name = ?
			 ON CONFLICT (function_id, hour) DO UPDATE SET requests = requests + excluded.requests`,
			hour.Unix(), n, name); err != nil {
			return fmt.Errorf("add requests of %s: %w", name, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM request_counts WHERE hour < ?`,
		hour.Add(-keepRequests).Unix()); err != nil {
		return fmt.Errorf("delete old request counts: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("add requests: %w", err)
	}
	return nil
}

// RequestsSince returns each function's requests in the hours from the one
// that holds since, by name. Functions with none are left out.
func (s *Store) RequestsSince(ctx context.Context, since time.Time) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT f.name, SUM(r.requests) FROM request_counts r JOIN functions f ON f.id = r.function_id
		 WHERE r.hour >= ? GROUP BY f.name`, since.Truncate(time.Hour).Unix())
	if err != nil {
		return nil, fmt.Errorf("count requests: %w", err)
	}
	defer func() { _ = rows.Close() }()
	counts := map[string]int64{}
	for rows.Next() {
		var name string
		var n int64
		if err := rows.Scan(&name, &n); err != nil {
			return nil, fmt.Errorf("count requests: %w", err)
		}
		counts[name] = n
	}
	return counts, rows.Err()
}
