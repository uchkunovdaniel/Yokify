package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Function is an app the user deploys again and again.
type Function struct {
	ID       int64
	Name     string
	Source   string // image, folder or git
	Settings string // JSON, what the last deploy used
	Public   bool   // whether it has a public link
}

// SaveFunction returns the ID of the function with this name, creating it on
// its first deploy. Every deploy replaces its source and settings, so they
// always describe the latest one.
func (s *Store) SaveFunction(ctx context.Context, name, source, settings string) (int64, error) {
	var id int64
	err := s.db.QueryRowContext(ctx,
		`INSERT INTO functions (name, source, settings, created_at) VALUES (?, ?, ?, ?)
		 ON CONFLICT (name) DO UPDATE SET source = excluded.source, settings = excluded.settings
		 RETURNING id`,
		name, source, settings, now()).Scan(&id)
	if err != nil {
		return 0, fmt.Errorf("save function %s: %w", name, err)
	}
	return id, nil
}

// ListFunctions returns every function, by name.
func (s *Store) ListFunctions(ctx context.Context) ([]Function, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, source, settings, public FROM functions ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list functions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var list []Function
	for rows.Next() {
		var f Function
		if err := rows.Scan(&f.ID, &f.Name, &f.Source, &f.Settings, &f.Public); err != nil {
			return nil, fmt.Errorf("list functions: %w", err)
		}
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list functions: %w", err)
	}
	return list, nil
}

// DeleteFunction deletes the function with this name and, with it, its
// deployments, and returns how many deployments went. ErrNotFound if there
// is no such function.
func (s *Store) DeleteFunction(ctx context.Context, name string) (int64, error) {
	var deployments int64
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(d.id) FROM functions f LEFT JOIN deployments d ON d.function_id = f.id
		 WHERE f.name = ? GROUP BY f.id`, name).Scan(&deployments)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("delete function %s: %w", name, err)
	}
	// The deployments go with it: ON DELETE CASCADE.
	if _, err := s.db.ExecContext(ctx, `DELETE FROM functions WHERE name = ?`, name); err != nil {
		return 0, fmt.Errorf("delete function %s: %w", name, err)
	}
	return deployments, nil
}

// GetFunction returns the function with this name, or ErrNotFound.
func (s *Store) GetFunction(ctx context.Context, name string) (Function, error) {
	var f Function
	err := s.db.QueryRowContext(ctx,
		`SELECT id, name, source, settings, public FROM functions WHERE name = ?`, name).
		Scan(&f.ID, &f.Name, &f.Source, &f.Settings, &f.Public)
	if errors.Is(err, sql.ErrNoRows) {
		return f, ErrNotFound
	}
	if err != nil {
		return f, fmt.Errorf("get function %s: %w", name, err)
	}
	return f, nil
}

// SetFunctionPublic gives the function a public link, or takes it away.
// ErrNotFound if there is no such function.
func (s *Store) SetFunctionPublic(ctx context.Context, name string, public bool) error {
	res, err := s.db.ExecContext(ctx, `UPDATE functions SET public = ? WHERE name = ?`, public, name)
	if err != nil {
		return fmt.Errorf("set function %s public: %w", name, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set function %s public: %w", name, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// PublicFunctions returns the names of the functions with a public link, in order.
func (s *Store) PublicFunctions(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM functions WHERE public = 1 ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("list public functions: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, fmt.Errorf("list public functions: %w", err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list public functions: %w", err)
	}
	return names, nil
}
