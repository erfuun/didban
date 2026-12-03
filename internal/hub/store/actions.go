package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Run states of an ActionRun.
const (
	RunRunning = "running"
	RunOK      = "ok"
	RunFailed  = "failed"
	RunLost    = "lost" // the agent could not be reached any more
)

// maxActionRuns bounds the audit: the oldest finished runs go first.
const maxActionRuns = 500

// ActionRun is one execution of a named action.
type ActionRun struct {
	ID        int64
	Host      string
	ActionID  string
	Label     string
	Project   string
	Service   string
	Kind      string
	Actor     string
	AgentRun  string
	State     string // running, ok, failed or lost
	ExitCode  int
	Error     string
	Output    string
	StartedAt time.Time
	// FinishedAt is zero while the run is going.
	FinishedAt time.Time
}

const actionCols = `id, host, action_id, label, project, service, kind, actor, agent_run, state, exit_code, error, output, started_ns, finished_ns`

func scanActionRun(sc interface{ Scan(...any) error }) (ActionRun, error) {
	var r ActionRun
	var started, finished int64
	err := sc.Scan(&r.ID, &r.Host, &r.ActionID, &r.Label, &r.Project, &r.Service, &r.Kind, &r.Actor,
		&r.AgentRun, &r.State, &r.ExitCode, &r.Error, &r.Output, &started, &finished)
	if err != nil {
		return ActionRun{}, err
	}
	r.StartedAt = time.Unix(0, started).UTC()
	if finished != 0 {
		r.FinishedAt = time.Unix(0, finished).UTC()
	}
	return r, nil
}

// CreateActionRun records a run that has just started and returns its id. It
// also trims the audit to the newest maxActionRuns finished runs.
func (s *Store) CreateActionRun(ctx context.Context, r ActionRun) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO action_runs (host, action_id, label, project, service, kind, actor, agent_run, state, started_ns)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'running', ?)`,
		r.Host, r.ActionID, r.Label, r.Project, r.Service, r.Kind, r.Actor, r.AgentRun, r.StartedAt.UnixNano())
	if err != nil {
		return 0, fmt.Errorf("create action run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, fmt.Errorf("create action run: %w", err)
	}
	_, err = s.db.ExecContext(ctx,
		`DELETE FROM action_runs WHERE state <> 'running' AND id NOT IN
		   (SELECT id FROM action_runs ORDER BY id DESC LIMIT ?)`, maxActionRuns)
	if err != nil {
		return id, fmt.Errorf("trim action runs: %w", err)
	}
	return id, nil
}

// UpdateActionRun stores the progress of a run: its output so far and, once
// it has ended, its state, exit code, error and end time.
func (s *Store) UpdateActionRun(ctx context.Context, r ActionRun) error {
	var finished int64
	if !r.FinishedAt.IsZero() {
		finished = r.FinishedAt.UnixNano()
	}
	_, err := s.db.ExecContext(ctx,
		`UPDATE action_runs SET state = ?, exit_code = ?, error = ?, output = ?, finished_ns = ? WHERE id = ?`,
		r.State, r.ExitCode, r.Error, r.Output, finished, r.ID)
	if err != nil {
		return fmt.Errorf("update action run: %w", err)
	}
	return nil
}

// GetActionRun returns one run with its output, or ErrNotFound.
func (s *Store) GetActionRun(ctx context.Context, id int64) (ActionRun, error) {
	r, err := scanActionRun(s.db.QueryRowContext(ctx, `SELECT `+actionCols+` FROM action_runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return ActionRun{}, ErrNotFound
	}
	if err != nil {
		return ActionRun{}, fmt.Errorf("read action run: %w", err)
	}
	return r, nil
}

// ListActionRuns returns the newest runs first, without their output.
func (s *Store) ListActionRuns(ctx context.Context, limit int) ([]ActionRun, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, host, action_id, label, project, service, kind, actor, agent_run, state, exit_code, error, '', started_ns, finished_ns
		 FROM action_runs ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("list action runs: %w", err)
	}
	return collectActionRuns(rows)
}

// OpenActionRuns returns the runs that have not ended, oldest first, so the
// hub can follow them again after a restart.
func (s *Store) OpenActionRuns(ctx context.Context) ([]ActionRun, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+actionCols+` FROM action_runs WHERE state = 'running' ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list open action runs: %w", err)
	}
	return collectActionRuns(rows)
}

func collectActionRuns(rows *sql.Rows) ([]ActionRun, error) {
	defer rows.Close()
	out := []ActionRun{}
	for rows.Next() {
		r, err := scanActionRun(rows)
		if err != nil {
			return nil, fmt.Errorf("read action run: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
