package store

import (
	"context"
	"fmt"
)

// Which deployments a function can be rolled back to.
const (
	RollbackEvery = "every" // each deployment's image is kept
	RollbackLast  = "last"  // only the previous version's image is kept
)

// Settings are Yōkify's own settings, changed from the Settings page.
type Settings struct {
	Rollback string `json:"rollback"` // RollbackEvery or RollbackLast
}

// Validate reports a setting with a value Yōkify doesn't know.
func (s Settings) Validate() error {
	if s.Rollback != RollbackEvery && s.Rollback != RollbackLast {
		return fmt.Errorf("rollback must be %q or %q, not %q", RollbackEvery, RollbackLast, s.Rollback)
	}
	return nil
}

// GetSettings returns the saved settings, with the default for any not saved.
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	settings := Settings{Rollback: RollbackLast}
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return settings, fmt.Errorf("get settings: %w", err)
	}
	defer func() { _ = rows.Close() }()

	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return settings, fmt.Errorf("get settings: %w", err)
		}
		if key == "rollback" {
			settings.Rollback = value
		}
	}
	if err := rows.Err(); err != nil {
		return settings, fmt.Errorf("get settings: %w", err)
	}
	return settings, nil
}

// SaveSettings saves every setting. Call Validate first.
func (s *Store) SaveSettings(ctx context.Context, settings Settings) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES ('rollback', ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`, settings.Rollback)
	if err != nil {
		return fmt.Errorf("save settings: %w", err)
	}
	return nil
}
