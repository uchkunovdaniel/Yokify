package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// ErrAccountExists means the account was already created.
var ErrAccountExists = errors.New("the account already exists")

// User is the owner's account.
type User struct {
	ID           int64
	Username     string
	PasswordHash string // Argon2id in PHC form
}

// HasUser reports whether the account was created.
func (s *Store) HasUser(ctx context.Context) (bool, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n); err != nil {
		return false, fmt.Errorf("look for the account: %w", err)
	}
	return n > 0, nil
}

// CreateUser creates the account. Only one can exist, so a second call gets
// ErrAccountExists, also when two arrive at once.
func (s *Store) CreateUser(ctx context.Context, username, passwordHash string) (User, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, username, password_hash, created_at) VALUES (1, ?, ?, ?) ON CONFLICT (id) DO NOTHING`,
		username, passwordHash, now())
	if err != nil {
		return User{}, fmt.Errorf("create the account: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return User{}, ErrAccountExists
	}
	return User{ID: 1, Username: username, PasswordHash: passwordHash}, nil
}

// GetUser returns the account, or ErrNotFound before it is created.
func (s *Store) GetUser(ctx context.Context) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx, `SELECT id, username, password_hash FROM users`).
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("get the account: %w", err)
	}
	return u, nil
}

// DeleteUser deletes the account and its sessions, so the next launch asks
// for a new one.
func (s *Store) DeleteUser(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM sessions`); err != nil {
		return fmt.Errorf("delete the sessions: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM users`); err != nil {
		return fmt.Errorf("delete the account: %w", err)
	}
	return tx.Commit()
}

// CreateSession records a signed-in browser by the hash of its token.
func (s *Store) CreateSession(ctx context.Context, tokenHash string, userID int64, expires time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (token_hash, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)`,
		tokenHash, userID, now(), expires.UTC().Format(timeFormat))
	if err != nil {
		return fmt.Errorf("create a session: %w", err)
	}
	return nil
}

// SessionUser is the account a session token hash belongs to, or ErrNotFound
// when there is no such session or it has expired.
func (s *Store) SessionUser(ctx context.Context, tokenHash string) (User, error) {
	var u User
	err := s.db.QueryRowContext(ctx,
		`SELECT u.id, u.username, u.password_hash FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = ? AND s.expires_at > ?`, tokenHash, now()).
		Scan(&u.ID, &u.Username, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find the session: %w", err)
	}
	return u, nil
}

// DeleteSession signs a browser out.
func (s *Store) DeleteSession(ctx context.Context, tokenHash string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE token_hash = ?`, tokenHash); err != nil {
		return fmt.Errorf("delete the session: %w", err)
	}
	return nil
}

// DeleteExpiredSessions removes the sessions that have run out.
func (s *Store) DeleteExpiredSessions(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at <= ?`, now()); err != nil {
		return fmt.Errorf("delete expired sessions: %w", err)
	}
	return nil
}
