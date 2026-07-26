package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors of the evolution persistence layer, matchable with errors.Is.
var (
	ErrDuplicateEvolutionRun = errors.New("evolution run already exists")
	ErrEvolutionRunNotFound  = errors.New("evolution run not found")
	ErrInvalidEvolutionState = errors.New("invalid evolution state")
)

// evolutionRunStates lists the allowed lifecycle states for an evolution run.
var evolutionRunStates = map[string]bool{
	"queued": true, "running": true, "interrupted": true,
	"completed": true, "cancelled": true, "failed": true,
}

// EvolutionRun is one reproducible evolution session scoped to a project.
type EvolutionRun struct {
	ID, ProjectID, Seed                             int64
	RunKey, Language, Profile                       string
	BaseSHA256, ManifestSHA256, State, ArtifactRoot string
	CreatedAt, UpdatedAt                            time.Time
}

// migration006 creates the evolution run and candidate tables. Both tables ship
// in a single atomic migration so a partially applied schema is impossible.
func migration006(tx queryLoggerTx, isPostgres bool) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS evolution_runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT, project_id INTEGER NOT NULL, run_key TEXT NOT NULL UNIQUE,
			language TEXT NOT NULL DEFAULT '', profile TEXT NOT NULL DEFAULT '', base_sha256 TEXT NOT NULL DEFAULT '',
			manifest_sha256 TEXT NOT NULL DEFAULT '', seed INTEGER NOT NULL DEFAULT 0, state TEXT NOT NULL DEFAULT 'queued',
			artifact_root TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
			FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE)`,
		`CREATE INDEX IF NOT EXISTS idx_evolution_runs_project ON evolution_runs(project_id)`,
		`CREATE INDEX IF NOT EXISTS idx_evolution_runs_state ON evolution_runs(state)`,
		`CREATE TABLE IF NOT EXISTS evolution_candidates (
			id INTEGER PRIMARY KEY AUTOINCREMENT, run_id INTEGER NOT NULL, candidate_key TEXT NOT NULL,
			canonical_sha256 TEXT NOT NULL DEFAULT '', generation INTEGER NOT NULL DEFAULT 0,
			state TEXT NOT NULL DEFAULT 'pending', rank INTEGER NOT NULL DEFAULT -1,
			fitness_json TEXT NOT NULL DEFAULT '{}', artifact_sha256 TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
			FOREIGN KEY (run_id) REFERENCES evolution_runs(id) ON DELETE CASCADE,
			UNIQUE(run_id, candidate_key))`,
		`CREATE INDEX IF NOT EXISTS idx_evolution_candidates_run ON evolution_candidates(run_id)`,
		`CREATE INDEX IF NOT EXISTS idx_evolution_candidates_run_state ON evolution_candidates(run_id, state)`,
	}
	for _, stmt := range stmts {
		if isPostgres {
			stmt = strings.ReplaceAll(stmt, "INTEGER PRIMARY KEY AUTOINCREMENT", "SERIAL PRIMARY KEY")
		}
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("exec: %s: %w", stmt, err)
		}
	}
	return nil
}

// resolveEvolutionState defaults an empty state and rejects unknown values.
func resolveEvolutionState(state, fallback string, allowed map[string]bool) (string, error) {
	if state == "" {
		state = fallback
	}
	if !allowed[state] {
		return "", fmt.Errorf("%w: %q", ErrInvalidEvolutionState, state)
	}
	return state, nil
}

// evolutionNow renders the current instant in the UTC RFC3339 form stored on disk.
func evolutionNow() string { return time.Now().UTC().Format(time.RFC3339) }

// parseEvolutionStamps converts a stored RFC3339 pair back into UTC times.
func parseEvolutionStamps(createdAt, updatedAt string) (time.Time, time.Time, error) {
	created, createdErr := time.Parse(time.RFC3339, createdAt)
	updated, updatedErr := time.Parse(time.RFC3339, updatedAt)
	if err := errors.Join(createdErr, updatedErr); err != nil {
		return time.Time{}, time.Time{}, fmt.Errorf("parse evolution timestamps: %w", err)
	}
	return created.UTC(), updated.UTC(), nil
}

// evolutionRowID runs a single-id lookup and reports whether the row exists.
func (s *Store) evolutionRowID(ctx context.Context, q string, args ...any) (int64, bool, error) {
	var id int64
	switch err := s.db.QueryRowContext(ctx, s.query(q), args...).Scan(&id); {
	case errors.Is(err, sql.ErrNoRows):
		return 0, false, nil
	case err != nil:
		return 0, false, err
	}
	return id, true, nil
}

// CreateEvolutionRun stores a new run and returns its row ID. An empty State
// defaults to "queued"; a known run_key returns ErrDuplicateEvolutionRun.
func (s *Store) CreateEvolutionRun(ctx context.Context, run EvolutionRun) (int64, error) {
	if run.ProjectID <= 0 || run.RunKey == "" || run.Language == "" {
		return 0, fmt.Errorf("create evolution run: project_id, run_key and language are required")
	}
	state, err := resolveEvolutionState(run.State, "queued", evolutionRunStates)
	if err != nil {
		return 0, fmt.Errorf("create evolution run %q: %w", run.RunKey, err)
	}
	if _, exists, err := s.evolutionRowID(ctx, `SELECT id FROM evolution_runs WHERE run_key = ?`, run.RunKey); err != nil {
		return 0, fmt.Errorf("lookup evolution run %q: %w", run.RunKey, err)
	} else if exists {
		return 0, fmt.Errorf("create evolution run %q: %w", run.RunKey, ErrDuplicateEvolutionRun)
	}

	now := evolutionNow()
	id, err := s.insertAndGetID(ctx, `INSERT INTO evolution_runs
		(project_id, run_key, language, profile, base_sha256, manifest_sha256, seed, state, artifact_root, created_at, updated_at)
		VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		run.ProjectID, run.RunKey, run.Language, run.Profile, run.BaseSHA256,
		run.ManifestSHA256, run.Seed, state, run.ArtifactRoot, now, now)
	if err != nil {
		return 0, fmt.Errorf("insert evolution run %q: %w", run.RunKey, err)
	}
	return id, nil
}

// GetEvolutionRun loads a run by run_key and returns ErrEvolutionRunNotFound when
// no row matches.
func (s *Store) GetEvolutionRun(ctx context.Context, runKey string) (EvolutionRun, error) {
	var run EvolutionRun
	var createdAt, updatedAt string
	err := s.db.QueryRowContext(ctx, s.query(`SELECT id, project_id, run_key, language, profile,
		base_sha256, manifest_sha256, seed, state, artifact_root, created_at, updated_at
		FROM evolution_runs WHERE run_key = ?`), runKey).Scan(
		&run.ID, &run.ProjectID, &run.RunKey, &run.Language, &run.Profile, &run.BaseSHA256,
		&run.ManifestSHA256, &run.Seed, &run.State, &run.ArtifactRoot, &createdAt, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return EvolutionRun{}, fmt.Errorf("get evolution run %q: %w", runKey, ErrEvolutionRunNotFound)
	}
	if err != nil {
		return EvolutionRun{}, fmt.Errorf("get evolution run %q: %w", runKey, err)
	}
	if run.CreatedAt, run.UpdatedAt, err = parseEvolutionStamps(createdAt, updatedAt); err != nil {
		return EvolutionRun{}, fmt.Errorf("get evolution run %q: %w", runKey, err)
	}
	return run, nil
}

// UpdateEvolutionRunState transitions a run and refreshes updated_at. Unknown
// states return ErrInvalidEvolutionState, unknown runs ErrEvolutionRunNotFound.
func (s *Store) UpdateEvolutionRunState(ctx context.Context, runID int64, state string) error {
	valid, err := resolveEvolutionState(state, "", evolutionRunStates)
	if err != nil {
		return fmt.Errorf("update evolution run %d: %w", runID, err)
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE evolution_runs SET state = ?, updated_at = ? WHERE id = ?`, valid, evolutionNow(), runID)
	if err != nil {
		return fmt.Errorf("update evolution run %d: %w", runID, err)
	}
	if affected, err := res.RowsAffected(); err == nil && affected == 0 {
		return fmt.Errorf("update evolution run %d: %w", runID, ErrEvolutionRunNotFound)
	}
	return nil
}

// MarkInterruptedEvolutionRuns moves every "running" row to "interrupted" and
// reports the affected count so a restart can recover orphaned runs.
func (s *Store) MarkInterruptedEvolutionRuns(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE evolution_runs SET state = 'interrupted', updated_at = ? WHERE state = 'running'`, evolutionNow())
	if err != nil {
		return 0, fmt.Errorf("mark interrupted evolution runs: %w", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("mark interrupted evolution runs: %w", err)
	}
	return affected, nil
}
