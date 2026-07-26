package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

func newEvolutionStore(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	projectID, err := st.InsertProject(context.Background(), &dna.Project{Name: "evolution", RootPath: ".", DetectedAt: time.Now()})
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}
	return st, projectID
}

func evolutionRunFixture(projectID int64, runKey string) store.EvolutionRun {
	return store.EvolutionRun{
		ProjectID: projectID, RunKey: runKey, Language: "java", Profile: "spring-service",
		BaseSHA256: "base-sha", ManifestSHA256: "manifest-sha", Seed: 42, ArtifactRoot: ".phanes/" + runKey,
	}
}

func mustCreateRun(t *testing.T, st *store.Store, projectID int64, runKey string) int64 {
	t.Helper()
	id, err := st.CreateEvolutionRun(context.Background(), evolutionRunFixture(projectID, runKey))
	if err != nil {
		t.Fatalf("create run %q: %v", runKey, err)
	}
	return id
}

func mustGetRun(t *testing.T, st *store.Store, runKey string) store.EvolutionRun {
	t.Helper()
	run, err := st.GetEvolutionRun(context.Background(), runKey)
	if err != nil {
		t.Fatalf("get run %q: %v", runKey, err)
	}
	return run
}

func TestEvolutionRunRoundtrip(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	id := mustCreateRun(t, st, projectID, "run-alpha")

	got := mustGetRun(t, st, "run-alpha")
	want := evolutionRunFixture(projectID, "run-alpha")
	want.ID, want.State = id, "queued"
	want.CreatedAt, want.UpdatedAt = got.CreatedAt, got.UpdatedAt
	if got != want {
		t.Errorf("run = %+v, want %+v", got, want)
	}
	if got.CreatedAt.Location() != time.UTC || !got.CreatedAt.Equal(got.CreatedAt.Truncate(time.Second)) {
		t.Errorf("created_at not normalized to UTC seconds: %v", got.CreatedAt)
	}
	if got.UpdatedAt.Before(got.CreatedAt) {
		t.Errorf("updated_at %v precedes created_at %v", got.UpdatedAt, got.CreatedAt)
	}
}

func TestEvolutionRunRejectsInvalidInput(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	ctx := context.Background()
	runID := mustCreateRun(t, st, projectID, "run-dup")
	createRun := func(mutate func(*store.EvolutionRun)) func() error {
		return func() error {
			run := evolutionRunFixture(projectID, "run-case")
			mutate(&run)
			_, err := st.CreateEvolutionRun(ctx, run)
			return err
		}
	}

	tests := []struct {
		name    string
		call    func() error
		wantErr error
	}{
		{"duplicate run key", createRun(func(r *store.EvolutionRun) { r.RunKey = "run-dup" }), store.ErrDuplicateEvolutionRun},
		{"unknown run state", createRun(func(r *store.EvolutionRun) { r.State = "warping" }), store.ErrInvalidEvolutionState},
		{"candidate state on run", createRun(func(r *store.EvolutionRun) { r.State = "survived" }), store.ErrInvalidEvolutionState},
		{"missing project", createRun(func(r *store.EvolutionRun) { r.ProjectID = 0 }), nil},
		{"missing run key", createRun(func(r *store.EvolutionRun) { r.RunKey = "" }), nil},
		{"missing language", createRun(func(r *store.EvolutionRun) { r.Language = "" }), nil},
		{"state update on unknown run", func() error { return st.UpdateEvolutionRunState(ctx, runID+999, "running") }, store.ErrEvolutionRunNotFound},
		{"unknown state update", func() error { return st.UpdateEvolutionRunState(ctx, runID, "teleported") }, store.ErrInvalidEvolutionState},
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
	if got := mustGetRun(t, st, "run-dup"); got.State != "queued" {
		t.Errorf("rejected transitions mutated state to %q", got.State)
	}
}

func TestEvolutionRunStateTransitions(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	runID := mustCreateRun(t, st, projectID, "run-state")
	for _, state := range []string{"running", "interrupted", "completed", "cancelled", "failed", "queued"} {
		if err := st.UpdateEvolutionRunState(context.Background(), runID, state); err != nil {
			t.Fatalf("transition to %s: %v", state, err)
		}
		if got := mustGetRun(t, st, "run-state"); got.State != state {
			t.Fatalf("state = %q, want %q", got.State, state)
		}
	}
}

func TestEvolutionMarkInterruptedRuns(t *testing.T) {
	st, projectID := newEvolutionStore(t)
	ctx := context.Background()
	runningID := mustCreateRun(t, st, projectID, "run-running")
	completedID := mustCreateRun(t, st, projectID, "run-completed")
	mustCreateRun(t, st, projectID, "run-queued")
	for id, state := range map[int64]string{runningID: "running", completedID: "completed"} {
		if err := st.UpdateEvolutionRunState(ctx, id, state); err != nil {
			t.Fatalf("set %s: %v", state, err)
		}
	}

	affected, err := st.MarkInterruptedEvolutionRuns(ctx)
	if err != nil {
		t.Fatalf("mark interrupted: %v", err)
	}
	if affected != 1 {
		t.Fatalf("affected = %d, want 1", affected)
	}
	for key, want := range map[string]string{"run-running": "interrupted", "run-completed": "completed", "run-queued": "queued"} {
		if got := mustGetRun(t, st, key); got.State != want {
			t.Errorf("%s state = %q, want %q", key, got.State, want)
		}
	}
	if again, err := st.MarkInterruptedEvolutionRuns(ctx); err != nil || again != 0 {
		t.Errorf("second sweep affected = %d (err %v), want 0", again, err)
	}
}
