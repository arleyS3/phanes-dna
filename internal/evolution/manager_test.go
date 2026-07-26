package evolution

import (
	"context"
	"errors"
	"testing"
	"time"
)

// stubRecorder and stubEvaluator satisfy the manager dependencies without recording
// anything. The contract slice only needs them to build a Manager.
type stubRecorder struct{}

func (stubRecorder) CreateRun(context.Context, RunRequest) (int64, error) { return 1, nil }

func (stubRecorder) UpdateRunState(context.Context, int64, string) error { return nil }

func (stubRecorder) SaveCandidateResult(context.Context, int64, CandidateResult) error { return nil }

type stubEvaluator struct{}

func (stubEvaluator) Evaluate(context.Context, CandidateJob) (CandidateResult, error) {
	return CandidateResult{State: CandidateStateSurvived}, nil
}

// startRequestFor builds a start request whose manifest carries one candidate per ID.
func startRequestFor(runKey string, candidateIDs ...string) StartRequest {
	manifest := LoadedManifest{Version: ManifestVersion, Language: "java", Profile: "plain-java",
		BaseSHA256: "base-hash", CanonicalSHA256: "manifest-hash"}
	for _, id := range candidateIDs {
		manifest.Candidates = append(manifest.Candidates, LoadedCandidate{ID: id, Generation: 2,
			CanonicalSHA256: "canonical-" + id, Edits: []Edit{{Operation: "create", TargetPath: "src/main/java/A.java"}}})
	}
	return StartRequest{ProjectID: 7, RunKey: runKey, ArtifactRoot: "artifacts", Seed: 42, Manifest: manifest}
}

// newContractManager builds a manager wired to the inert stubs.
func newContractManager(t *testing.T) *Manager {
	t.Helper()
	manager, err := NewManager(stubRecorder{}, stubEvaluator{}, ManagerOptions{})
	if err != nil {
		t.Fatalf("NewManager: unexpected error %v", err)
	}
	return manager
}

func TestManagerNewManagerAppliesOptionDefaults(t *testing.T) {
	manager := newContractManager(t)
	if manager.options.MaxParallel != defaultMaxParallel || manager.options.MaxCandidates != defaultMaxCandidates {
		t.Fatalf("options = %+v, want MaxParallel %d and MaxCandidates %d",
			manager.options, defaultMaxParallel, defaultMaxCandidates)
	}
	if manager.options.Clock == nil || manager.options.Clock().IsZero() {
		t.Fatal("Clock default is missing, want a time.Now fallback")
	}
	if manager.lifecycle == nil || manager.runs == nil {
		t.Fatal("NewManager did not initialise the lifecycle context and the run table")
	}
	explicit, err := NewManager(stubRecorder{}, stubEvaluator{}, ManagerOptions{MaxParallel: 4, MaxCandidates: 9})
	if err != nil {
		t.Fatalf("NewManager: unexpected error %v", err)
	}
	if explicit.options.MaxParallel != 4 || explicit.options.MaxCandidates != 9 {
		t.Fatalf("options = %+v, want the caller limits preserved", explicit.options)
	}
}

func TestManagerNewManagerRequiresDependencies(t *testing.T) {
	if _, err := NewManager(nil, stubEvaluator{}, ManagerOptions{}); !errors.Is(err, ErrMissingDependency) {
		t.Fatalf("nil recorder error = %v, want ErrMissingDependency", err)
	}
	if _, err := NewManager(stubRecorder{}, nil, ManagerOptions{}); !errors.Is(err, ErrMissingDependency) {
		t.Fatalf("nil evaluator error = %v, want ErrMissingDependency", err)
	}
}

func TestManagerValidatesStartRequest(t *testing.T) {
	for _, testCase := range []struct {
		name          string
		request       StartRequest
		maxCandidates int
		wantErr       error
	}{
		{"missing run key", startRequestFor("", "c1"), defaultMaxCandidates, ErrInvalidStartRequest},
		{"no candidates", startRequestFor("run-1"), defaultMaxCandidates, ErrInvalidStartRequest},
		{"candidates exceed MaxCandidates", startRequestFor("run-1", "c1", "c2", "c3"), 2, ErrTooManyCandidates},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			jobs, err := candidateJobs(testCase.request, testCase.maxCandidates)
			if !errors.Is(err, testCase.wantErr) {
				t.Fatalf("candidateJobs error = %v, want %v", err, testCase.wantErr)
			}
			if jobs != nil {
				t.Fatalf("jobs = %+v, want no jobs for a rejected request", jobs)
			}
		})
	}
	jobs, err := candidateJobs(startRequestFor("run-1", "c1", "c2"), 2)
	if err != nil {
		t.Fatalf("candidateJobs at the MaxCandidates boundary: unexpected error %v", err)
	}
	if len(jobs) != 2 {
		t.Fatalf("jobs = %d, want 2 accepted at the MaxCandidates boundary", len(jobs))
	}
	if jobs[0].RunKey != "run-1" || jobs[0].CandidateID != "c1" || jobs[0].CanonicalSHA256 != "canonical-c1" ||
		jobs[0].Generation != 2 || len(jobs[0].Edits) != 1 {
		t.Fatalf("job = %+v, want the manifest candidate fields mapped", jobs[0])
	}
}

func TestManagerRunHeaderProjectsManifestFields(t *testing.T) {
	header := runHeader(startRequestFor("run-9", "c1"))
	if header.RunKey != "run-9" || header.ProjectID != 7 || header.Seed != 42 ||
		header.ArtifactRoot != "artifacts" || header.Language != "java" || header.Profile != "plain-java" ||
		header.BaseSHA256 != "base-hash" || header.ManifestSHA256 != "manifest-hash" {
		t.Fatalf("header = %+v, want the start request and manifest fields", header)
	}
}

func TestManagerStatusAndResultsRejectUnknownRunKey(t *testing.T) {
	manager := newContractManager(t)
	if _, err := manager.Status("ghost"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Status = %v, want ErrRunNotFound", err)
	}
	if _, err := manager.Results("ghost"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Results = %v, want ErrRunNotFound", err)
	}
}

func TestManagerStatusReportsRunProgress(t *testing.T) {
	manager := newContractManager(t)
	stamp := time.Date(2026, time.July, 26, 12, 0, 0, 0, time.UTC)
	manager.runs["run-1"] = &run{id: 3, key: "run-1", state: RunStateRunning, pending: 1, evaluated: 2,
		survived: 1, rejected: 1, lastUpdate: stamp, done: make(chan struct{})}
	snapshot, err := manager.Status("run-1")
	if err != nil {
		t.Fatalf("Status: unexpected error %v", err)
	}
	if snapshot.RunKey != "run-1" || snapshot.State != RunStateRunning || snapshot.Pending != 1 ||
		snapshot.Evaluated != 2 || snapshot.Survived != 1 || snapshot.Rejected != 1 ||
		!snapshot.LastUpdate.Equal(stamp) {
		t.Fatalf("snapshot = %+v, want the stored run progress", snapshot)
	}
}

func TestManagerResultsOrderedByRankThenCandidateID(t *testing.T) {
	manager := newContractManager(t)
	manager.runs["run-2"] = &run{id: 4, key: "run-2", state: RunStateCompleted, evaluated: 3, survived: 3,
		done: make(chan struct{}), results: []CandidateResult{
			{CandidateID: "beta", CanonicalSHA256: "canonical-beta", State: CandidateStateSurvived, Rank: 2},
			{CandidateID: "gamma", CanonicalSHA256: "canonical-gamma", State: CandidateStateSurvived,
				Rank: 1, FitnessJSON: `{"score":1}`},
			{CandidateID: "alpha", CanonicalSHA256: "canonical-alpha", State: CandidateStateSurvived, Rank: 2},
		}}
	results, err := manager.Results("run-2")
	if err != nil {
		t.Fatalf("Results: unexpected error %v", err)
	}
	got := []string{}
	for _, result := range results {
		got = append(got, result.CandidateID)
	}
	if len(got) != 3 || got[0] != "gamma" || got[1] != "alpha" || got[2] != "beta" {
		t.Fatalf("Results order = %v, want [gamma alpha beta]", got)
	}
	if results[0].CanonicalSHA256 != "canonical-gamma" || results[0].FitnessJSON != `{"score":1}` {
		t.Fatalf("first result = %+v, want the stored candidate payload", results[0])
	}
	results[0].CandidateID = "mutated"
	stored, err := manager.Results("run-2")
	if err != nil {
		t.Fatalf("Results: unexpected error %v", err)
	}
	if stored[0].CandidateID != "gamma" {
		t.Fatalf("stored result = %+v, want Results to return a defensive copy", stored[0])
	}
}
