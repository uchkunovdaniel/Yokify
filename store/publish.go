package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Publish is how public links are served.
type Publish struct {
	Provider        string // off or domain
	DashboardPublic bool   // whether the dashboard has a link too
	Settings        string // JSON: every provider's settings under its name
}

// GetPublish returns how public links are served: off until saved.
func (s *Store) GetPublish(ctx context.Context) (Publish, error) {
	p := Publish{Provider: "off", Settings: "{}"}
	err := s.db.QueryRowContext(ctx, `SELECT provider, dashboard_public, settings FROM publish`).
		Scan(&p.Provider, &p.DashboardPublic, &p.Settings)
	if errors.Is(err, sql.ErrNoRows) {
		return p, nil
	}
	if err != nil {
		return p, fmt.Errorf("get public link settings: %w", err)
	}
	return p, nil
}

// SavePublish saves how public links are served.
func (s *Store) SavePublish(ctx context.Context, p Publish) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO publish (id, provider, dashboard_public, settings) VALUES (1, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET provider = excluded.provider,
		   dashboard_public = excluded.dashboard_public, settings = excluded.settings`,
		p.Provider, p.DashboardPublic, p.Settings)
	if err != nil {
		return fmt.Errorf("save public link settings: %w", err)
	}
	return nil
}
