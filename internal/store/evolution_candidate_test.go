package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/store"
)

func mustSaveCandidate(t *testing.T, st *store.Store, c store.EvolutionCandidate) int64 {
	t.Helper()
	id, err := st.SaveEvolutionCandidate(context.Background(), c)
	if err != nil {
		t.Fatalf("save candidate %q: %v", c.CandidateKey, err)
	}
	return id
}

func mustListCandidates(t *testing.T, st *store.Store, runID int64) []store.EvolutionCandidate {
	t.Helper()
	list, err := st.ListEvolutionCandidates(context.Background(), runID)
	if err != nil {
		t.Fatalf("list candidates of run %d: %v", runID, err)
	}
	return list
}

func TestEvolutionCandidateUpsert(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	runID := mustCreateRun(t, st, projectID, "run-upsert")
	candidate := store.EvolutionCandidate{
		RunID: runID, CandidateKey: "cand-1", CanonicalSHA256: "canon-1",
		Rank: 3, FitnessJSON: `{"score":1}`, ArtifactSHA256: "art-1",
	}
	firstID := mustSaveCandidate(t, st, candidate)

	inserted := mustListCandidates(t, st, runID)
	if len(inserted) != 1 || inserted[0].State != "pending" || inserted[0].Rank != 3 {
		t.Fatalf("unexpected inserted candidate: %+v", inserted)
	}

	candidate.State, candidate.Rank, candidate.Generation = "survived", 1, 2
	candidate.CanonicalSHA256, candidate.FitnessJSON, candidate.ArtifactSHA256 = "canon-2", `{"score":9}`, "art-2"
	if secondID := mustSaveCandidate(t, st, candidate); secondID != firstID {
		t.Fatalf("upsert created a new row: first=%d second=%d", firstID, secondID)
	}

	updated := mustListCandidates(t, st, runID)
	if len(updated) != 1 {
		t.Fatalf("expected 1 row after upsert, got %d", len(updated))
	}
	want := candidate
	want.ID, want.CreatedAt, want.UpdatedAt = firstID, inserted[0].CreatedAt, updated[0].UpdatedAt
	if updated[0] != want {
		t.Errorf("candidate = %+v, want %+v", updated[0], want)
	}
	if updated[0].UpdatedAt.Before(inserted[0].CreatedAt) {
		t.Errorf("updated_at %v precedes created_at %v", updated[0].UpdatedAt, inserted[0].CreatedAt)
	}
}

func TestEvolutionCandidateRejectsInvalidInput(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	ctx := context.Background()
	runID := mustCreateRun(t, st, projectID, "run-candidate-invalid")
	saveCandidate := func(c store.EvolutionCandidate) func() error {
		return func() error { _, err := st.SaveEvolutionCandidate(ctx, c); return err }
	}

	tests := []struct {
		name    string
		call    func() error
		wantErr error
	}{
		{"candidate of unknown run", saveCandidate(store.EvolutionCandidate{RunID: runID + 999, CandidateKey: "ghost"}), store.ErrEvolutionRunNotFound},
		{"unknown candidate state", saveCandidate(store.EvolutionCandidate{RunID: runID, CandidateKey: "cand-x", State: "bogus"}), store.ErrInvalidEvolutionState},
		{"missing candidate key", saveCandidate(store.EvolutionCandidate{RunID: runID}), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call()
			if err == nil {
				t.Fatal("expected error, got nil")
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
		})
	}
	if rows := mustListCandidates(t, st, runID); len(rows) != 0 {
		t.Errorf("rejected candidates persisted %d rows", len(rows))
	}
}

func TestEvolutionCandidateOrderingIsDeterministic(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	runID := mustCreateRun(t, st, projectID, "run-order")
	for _, c := range []store.EvolutionCandidate{
		{RunID: runID, CandidateKey: "cand-c", Rank: 2, State: "survived"},
		{RunID: runID, CandidateKey: "cand-a", Rank: 2, State: "survived"},
		{RunID: runID, CandidateKey: "cand-b", Rank: 1, State: "evaluating"},
		{RunID: runID, CandidateKey: "cand-d", State: "rejected"},
	} {
		mustSaveCandidate(t, st, c)
	}

	got := mustListCandidates(t, st, runID)
	want := []string{"cand-d", "cand-b", "cand-a", "cand-c"}
	if len(got) != len(want) {
		t.Fatalf("got %d candidates, want %d", len(got), len(want))
	}
	for i, key := range want {
		if got[i].CandidateKey != key {
			t.Fatalf("candidate[%d] = %q, want %q (full: %+v)", i, got[i].CandidateKey, key, got)
		}
	}
	if empty := mustListCandidates(t, st, runID+999); len(empty) != 0 {
		t.Errorf("unknown run returned %d candidates", len(empty))
	}
}

func TestEvolutionCandidatesCascadeWithProject(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	ctx := context.Background()
	runID := mustCreateRun(t, st, projectID, "run-cascade")
	mustSaveCandidate(t, st, store.EvolutionCandidate{RunID: runID, CandidateKey: "cand-1"})
	mustSaveCandidate(t, st, store.EvolutionCandidate{RunID: runID, CandidateKey: "cand-2"})

	if _, err := st.RawDB().ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, projectID); err != nil {
		t.Fatalf("delete project: %v", err)
	}
	if _, err := st.GetEvolutionRun(ctx, "run-cascade"); !errors.Is(err, store.ErrEvolutionRunNotFound) {
		t.Errorf("run survived project delete: %v", err)
	}
	if remaining := mustListCandidates(t, st, runID); len(remaining) != 0 {
		t.Errorf("candidates survived cascade: %d rows", len(remaining))
	}
}
