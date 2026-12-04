package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Results a deployment can have.
const (
	Building = "building"
	Success  = "success"
	Failed   = "failed"
)

// StartDeployment records a deploy of a function that has just begun and
// returns the deployment's ID.
func (s *Store) StartDeployment(ctx context.Context, functionID int64, image string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO deployments (function_id, image, started_at) VALUES (?, ?, ?)`,
		functionID, image, now())
	if err != nil {
		return 0, fmt.Errorf("start deployment of function %d: %w", functionID, err)
	}
	return res.LastInsertId()
}

// FinishDeployment records how a deploy ended, the ID of the image it left
// running ("" if it failed) and its build output.
func (s *Store) FinishDeployment(ctx context.Context, id int64, result, imageID, log string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE deployments SET finished_at = ?, result = ?, image_id = ?, log = ? WHERE id = ?`,
		now(), result, imageID, log, id)
	if err != nil {
		return fmt.Errorf("finish deployment %d: %w", id, err)
	}
	return nil
}

// FailUnfinished marks every deployment still building as failed, with a
// line saying why, and returns how many there were. A deploy still building
// when Yōkify starts was cut off when it last stopped, and never finishes.
func (s *Store) FailUnfinished(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE deployments SET result = ?, finished_at = ?, log = log || ? WHERE result = ?`,
		Failed, now(), "Yōkify stopped before this deploy finished\n", Building)
	if err != nil {
		return 0, fmt.Errorf("fail unfinished deployments: %w", err)
	}
	return res.RowsAffected()
}

// timeFormat is how times are stored: RFC 3339 in UTC with a fixed number of
// digits, so sorting the text sorts by time.
const timeFormat = "2006-01-02T15:04:05.000Z"

func now() string {
	return time.Now().UTC().Format(timeFormat)
}

// Deployment is one deploy of a function, as the API shows it.
type Deployment struct {
	ID         int64   `json:"id"`
	Function   string  `json:"function"`
	Source     string  `json:"source"`
	Image      string  `json:"image"`
	ImageID    string  `json:"imageId,omitempty"` // the exact image, once a deploy succeeded
	StartedAt  string  `json:"startedAt"`
	FinishedAt *string `json:"finishedAt"` // null while building
	Result     string  `json:"result"`
	Log        string  `json:"log,omitempty"` // only when one deployment is read
}

// ListDeployments returns the newest deployments first, without their logs:
// those of the named function, or of every function when function is empty.
func (s *Store) ListDeployments(ctx context.Context, function string, limit int) ([]Deployment, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT d.id, f.name, f.source, d.image, d.image_id, d.started_at, d.finished_at, d.result
		 FROM deployments d JOIN functions f ON f.id = d.function_id
		 WHERE ? = '' OR f.name = ?
		 ORDER BY d.started_at DESC, d.id DESC
		 LIMIT ?`, function, function, limit)
	if err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	defer func() { _ = rows.Close() }()

	list := []Deployment{}
	for rows.Next() {
		var d Deployment
		if err := rows.Scan(&d.ID, &d.Function, &d.Source, &d.Image, &d.ImageID, &d.StartedAt, &d.FinishedAt, &d.Result); err != nil {
			return nil, fmt.Errorf("list deployments: %w", err)
		}
		list = append(list, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list deployments: %w", err)
	}
	return list, nil
}

// GetDeployment returns one deployment with its log, or ErrNotFound.
func (s *Store) GetDeployment(ctx context.Context, id int64) (Deployment, error) {
	var d Deployment
	err := s.db.QueryRowContext(ctx,
		`SELECT d.id, f.name, f.source, d.image, d.image_id, d.started_at, d.finished_at, d.result, d.log
		 FROM deployments d JOIN functions f ON f.id = d.function_id
		 WHERE d.id = ?`, id).
		Scan(&d.ID, &d.Function, &d.Source, &d.Image, &d.ImageID, &d.StartedAt, &d.FinishedAt, &d.Result, &d.Log)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, fmt.Errorf("get deployment %d: %w", id, err)
	}
	return d, nil
}

// LastDeploymentNotOf returns the function's newest successful deployment
// whose image isn't imageID, without its log, or ErrNotFound.
func (s *Store) LastDeploymentNotOf(ctx context.Context, function, imageID string) (Deployment, error) {
	var d Deployment
	err := s.db.QueryRowContext(ctx,
		`SELECT d.id, f.name, f.source, d.image, d.image_id, d.started_at, d.finished_at, d.result
		 FROM deployments d JOIN functions f ON f.id = d.function_id
		 WHERE f.name = ? AND d.result = 'success' AND d.image_id != '' AND d.image_id != ?
		 ORDER BY d.started_at DESC, d.id DESC
		 LIMIT 1`, function, imageID).
		Scan(&d.ID, &d.Function, &d.Source, &d.Image, &d.ImageID, &d.StartedAt, &d.FinishedAt, &d.Result)
	if errors.Is(err, sql.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, fmt.Errorf("last deployment of %s: %w", function, err)
	}
	return d, nil
}

// ErrNotFound means the row asked for doesn't exist.
var ErrNotFound = errors.New("not found")
