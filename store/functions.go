package store

import (
	"context"
	"database/sql"
	"encoding/json"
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

	Hostnames []string // its own addresses, such as shop.com; never nil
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

// functionColumns are the columns scanFunction reads, in its order.
const functionColumns = `id, name, source, settings, public, hostnames`

type scanner interface {
	Scan(dest ...any) error
}

func scanFunction(row scanner) (Function, error) {
	var f Function
	var hosts string
	if err := row.Scan(&f.ID, &f.Name, &f.Source, &f.Settings, &f.Public, &hosts); err != nil {
		return f, err
	}
	if err := json.Unmarshal([]byte(hosts), &f.Hostnames); err != nil {
		return f, fmt.Errorf("read the addresses of %s: %w", f.Name, err)
	}
	if f.Hostnames == nil {
		f.Hostnames = []string{}
	}
	return f, nil
}

// ListFunctions returns every function, by name.
func (s *Store) ListFunctions(ctx context.Context) ([]Function, error) {
	return s.functions(ctx, "", "list functions")
}

// PublicFunctions returns the functions with a public link, by name.
func (s *Store) PublicFunctions(ctx context.Context) ([]Function, error) {
	return s.functions(ctx, "WHERE public = 1", "list public functions")
}

// functions returns the functions where says, by name; what names the
// work in errors.
func (s *Store) functions(ctx context.Context, where, what string) ([]Function, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+functionColumns+` FROM functions `+where+` ORDER BY name`)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	defer func() { _ = rows.Close() }()
	var list []Function
	for rows.Next() {
		f, err := scanFunction(rows)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		list = append(list, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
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
	f, err := scanFunction(s.db.QueryRowContext(ctx,
		`SELECT `+functionColumns+` FROM functions WHERE name = ?`, name))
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
	return s.updateFunction(ctx, name, "public", public)
}

// SetFunctionHostnames replaces the function's own addresses. ErrNotFound if
// there is no such function.
func (s *Store) SetFunctionHostnames(ctx context.Context, name string, hosts []string) error {
	b, err := json.Marshal(append([]string{}, hosts...)) // nil is saved as []
	if err != nil {
		return err
	}
	return s.updateFunction(ctx, name, "hostnames", string(b))
}

// updateFunction sets one column of the function with this name. column is
// always a constant of this package, never input.
func (s *Store) updateFunction(ctx context.Context, name, column string, value any) error {
	res, err := s.db.ExecContext(ctx, `UPDATE functions SET `+column+` = ? WHERE name = ?`, value, name)
	if err != nil {
		return fmt.Errorf("set %s of function %s: %w", column, name, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set %s of function %s: %w", column, name, err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
