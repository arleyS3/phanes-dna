package store

import (
	"context"
	"fmt"
	"time"
)

// evolutionCandidateStates lists the allowed lifecycle states for a candidate.
var evolutionCandidateStates = map[string]bool{
	"pending": true, "evaluating": true, "rejected": true, "survived": true,
}

// EvolutionCandidate is one generated variant evaluated inside a run.
type EvolutionCandidate struct {
	ID, RunID                            int64
	Generation, Rank                     int
	CandidateKey, CanonicalSHA256, State string
	FitnessJSON, ArtifactSHA256          string
	CreatedAt, UpdatedAt                 time.Time
}

// SaveEvolutionCandidate upserts a candidate keyed by (run_id, candidate_key): an
// existing row keeps its id and created_at while mutable columns are refreshed.
// Unknown runs return ErrEvolutionRunNotFound.
func (s *Store) SaveEvolutionCandidate(ctx context.Context, c EvolutionCandidate) (int64, error) {
	if c.RunID <= 0 || c.CandidateKey == "" {
		return 0, fmt.Errorf("save evolution candidate: run_id and candidate_key are required")
	}
	state, err := resolveEvolutionState(c.State, "pending", evolutionCandidateStates)
	if err != nil {
		return 0, fmt.Errorf("save evolution candidate %q: %w", c.CandidateKey, err)
	}
	if c.FitnessJSON == "" {
		c.FitnessJSON = "{}"
	}
	if _, exists, err := s.evolutionRowID(ctx, `SELECT id FROM evolution_runs WHERE id = ?`, c.RunID); err != nil {
		return 0, fmt.Errorf("lookup evolution run %d: %w", c.RunID, err)
	} else if !exists {
		return 0, fmt.Errorf("save evolution candidate %q: %w", c.CandidateKey, ErrEvolutionRunNotFound)
	}

	now := evolutionNow()
	id, exists, err := s.evolutionRowID(ctx,
		`SELECT id FROM evolution_candidates WHERE run_id = ? AND candidate_key = ?`, c.RunID, c.CandidateKey)
	if err != nil {
		return 0, fmt.Errorf("lookup evolution candidate %q: %w", c.CandidateKey, err)
	}
	if !exists {
		id, err = s.insertAndGetID(ctx, `INSERT INTO evolution_candidates
			(run_id, candidate_key, canonical_sha256, generation, state, rank, fitness_json, artifact_sha256, created_at, updated_at)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, c.RunID, c.CandidateKey, c.CanonicalSHA256,
			c.Generation, state, c.Rank, c.FitnessJSON, c.ArtifactSHA256, now, now)
		if err != nil {
			return 0, fmt.Errorf("insert evolution candidate %q: %w", c.CandidateKey, err)
		}
		return id, nil
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE evolution_candidates SET canonical_sha256 = ?, generation = ?,
		state = ?, rank = ?, fitness_json = ?, artifact_sha256 = ?, updated_at = ? WHERE id = ?`,
		c.CanonicalSHA256, c.Generation, state, c.Rank, c.FitnessJSON, c.ArtifactSHA256, now, id); err != nil {
		return 0, fmt.Errorf("update evolution candidate %q: %w", c.CandidateKey, err)
	}
	return id, nil
}

// ListEvolutionCandidates returns a run's candidates ordered by rank then
// candidate_key, so callers always observe a deterministic sequence.
func (s *Store) ListEvolutionCandidates(ctx context.Context, runID int64) ([]EvolutionCandidate, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`SELECT id, run_id, candidate_key, canonical_sha256, generation,
		state, rank, fitness_json, artifact_sha256, created_at, updated_at
		FROM evolution_candidates WHERE run_id = ? ORDER BY rank, candidate_key`), runID)
	if err != nil {
		return nil, fmt.Errorf("list evolution candidates for run %d: %w", runID, err)
	}
	defer rows.Close()

	candidates := []EvolutionCandidate{}
	for rows.Next() {
		var c EvolutionCandidate
		var createdAt, updatedAt string
		if err := rows.Scan(&c.ID, &c.RunID, &c.CandidateKey, &c.CanonicalSHA256, &c.Generation,
			&c.State, &c.Rank, &c.FitnessJSON, &c.ArtifactSHA256, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan evolution candidate: %w", err)
		}
		if c.CreatedAt, c.UpdatedAt, err = parseEvolutionStamps(createdAt, updatedAt); err != nil {
			return nil, err
		}
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}
