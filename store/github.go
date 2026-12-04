package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// GitHub is the GitHub App Yōkify created for itself.
type GitHub struct {
	AppID          int64
	Slug           string // the app's name in URLs
	PrivateKey     string // PEM
	WebhookSecret  string
	Account        string // the GitHub login that owns the app
	InstallationID int64  // 0 until the app is installed
}

// GetGitHub returns the app, or ErrNotFound when GitHub isn't connected.
func (s *Store) GetGitHub(ctx context.Context) (GitHub, error) {
	var g GitHub
	err := s.db.QueryRowContext(ctx,
		`SELECT app_id, slug, private_key, webhook_secret, account, installation_id FROM github WHERE id = 1`).
		Scan(&g.AppID, &g.Slug, &g.PrivateKey, &g.WebhookSecret, &g.Account, &g.InstallationID)
	if errors.Is(err, sql.ErrNoRows) {
		return GitHub{}, ErrNotFound
	}
	if err != nil {
		return GitHub{}, fmt.Errorf("get the GitHub App: %w", err)
	}
	return g, nil
}

// SaveGitHub saves the app in place of any saved before.
func (s *Store) SaveGitHub(ctx context.Context, g GitHub) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT OR REPLACE INTO github (id, app_id, slug, private_key, webhook_secret, account, installation_id)
		 VALUES (1, ?, ?, ?, ?, ?, ?)`,
		g.AppID, g.Slug, g.PrivateKey, g.WebhookSecret, g.Account, g.InstallationID)
	if err != nil {
		return fmt.Errorf("save the GitHub App: %w", err)
	}
	return nil
}

// SetGitHubInstallation records where the app was installed. ErrNotFound when
// there is no app.
func (s *Store) SetGitHubInstallation(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `UPDATE github SET installation_id = ? WHERE id = 1`, id)
	if err != nil {
		return fmt.Errorf("save the GitHub installation: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteGitHub forgets the app.
func (s *Store) DeleteGitHub(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM github`); err != nil {
		return fmt.Errorf("delete the GitHub App: %w", err)
	}
	return nil
}
