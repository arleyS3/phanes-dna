package evolution

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// poolRecorder captures the run header and the candidate results of a scheduled run.
type poolRecorder struct {
	mu        sync.Mutex
	createErr error
	creates   []RunRequest
	results   []CandidateResult
}

func (f *poolRecorder) CreateRun(_ context.Context, request RunRequest) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return 0, f.createErr
	}
	f.creates = append(f.creates, request)
	return int64(len(f.creates)), nil
}

func (f *poolRecorder) UpdateRunState(context.Context, int64, string) error { return nil }

func (f *poolRecorder) SaveCandidateResult(_ context.Context, _ int64, result CandidateResult) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.results = append(f.results, result)
	return nil
}

// counts reports created runs and saved candidate results.
func (f *poolRecorder) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.creates), len(f.results)
}

// poolEvaluator observes the concurrency peak reached by the dispatch loop: gate blocks
// every evaluation until released, started announces dispatches, hold keeps them overlapping.
type poolEvaluator struct {
	mu      sync.Mutex
	active  int
	peak    int
	seen    []string
	gate    chan struct{}
	started chan string
	hold    time.Duration
}

func (f *poolEvaluator) Evaluate(ctx context.Context, job CandidateJob) (CandidateResult, error) {
	f.mu.Lock()
	f.active++
	if f.active > f.peak {
		f.peak = f.active
	}
	f.seen = append(f.seen, job.CandidateID)
	f.mu.Unlock()
	defer func() {
		f.mu.Lock()
		f.active--
		f.mu.Unlock()
	}()
	if f.started != nil {
		select {
		case f.started <- job.CandidateID:
		default:
		}
	}
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return CandidateResult{}, ctx.Err()
		}
	}
	time.Sleep(f.hold)
	return CandidateResult{CandidateID: job.CandidateID, CanonicalSHA256: job.CanonicalSHA256,
		State: CandidateStateSurvived, FitnessJSON: `{"score":1}`}, nil
}

func (f *poolEvaluator) observed() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.peak, len(f.seen)
}

// newTestManager builds a manager around the scheduling doubles; the lifecycle slice reuses it.
func newTestManager(t *testing.T, recorder RunRecorder, evaluator Evaluator, options ManagerOptions) *Manager {
	t.Helper()
	manager, err := NewManager(recorder, evaluator, options)
	if err != nil {
		t.Fatalf("NewManager: unexpected error %v", err)
	}
	return manager
}

func waitForState(t *testing.T, manager *Manager, runKey, want string) RunSnapshot {
	t.Helper()
	snapshot, err := manager.Wait(runKey, 5*time.Second)
	if err != nil {
		t.Fatalf("Wait(%q): unexpected error %v", runKey, err)
	}
	if snapshot.State != want {
		t.Fatalf("Wait(%q) state = %q, want %q", runKey, snapshot.State, want)
	}
	return snapshot
}

func TestManagerStartIsAsynchronousAndCompletes(t *testing.T) {
	recorder := &poolRecorder{}
	evaluator := &poolEvaluator{gate: make(chan struct{})}
	manager := newTestManager(t, recorder, evaluator, ManagerOptions{})
	handle, err := manager.Start(context.Background(), startRequestFor("run-1", "c1", "c2", "c3"))
	if err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	if handle.RunID != 1 || handle.RunKey != "run-1" || handle.State != RunStateQueued {
		t.Fatalf("handle = %+v, want run ID 1, key run-1, state queued", handle)
	}
	queued, err := manager.Status("run-1")
	if err != nil {
		t.Fatalf("Status: unexpected error %v", err)
	}
	if queued.Pending != 3 || queued.Evaluated != 0 {
		t.Fatalf("Start blocked on evaluation: snapshot = %+v, want 3 pending / 0 evaluated", queued)
	}
	close(evaluator.gate)
	final := waitForState(t, manager, "run-1", RunStateCompleted)
	if final.Survived != 3 || final.Rejected != 0 || final.Pending != 0 || final.Evaluated != 3 {
		t.Fatalf("final snapshot = %+v, want 3 survived / 3 evaluated", final)
	}
	if final.LastUpdate.IsZero() {
		t.Fatal("final snapshot LastUpdate is zero, want the clock timestamp")
	}
	if _, saved := recorder.counts(); saved != 3 {
		t.Fatalf("recorder saved %d candidate results, want 3", saved)
	}
	// Field-level projection is asserted in manager_test.go; here the header only has to
	// reach the recorder untouched.
	if created := recorder.creates[0]; created.RunKey != "run-1" || created.Seed != 42 ||
		created.ManifestSHA256 != "manifest-hash" {
		t.Fatalf("CreateRun request = %+v, want the projected run header", created)
	}
}

func TestManagerStartRejectsBadRequestsBeforeCreatingARun(t *testing.T) {
	createErr := errors.New("store offline")
	failing := &poolRecorder{createErr: createErr}
	manager := newTestManager(t, failing, &poolEvaluator{}, ManagerOptions{})
	if _, err := manager.Start(context.Background(), startRequestFor("run-2", "c1")); !errors.Is(err, createErr) {
		t.Fatalf("Start error = %v, want the recorder failure", err)
	}
	if _, err := manager.Status("run-2"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Status after a failed Start = %v, want ErrRunNotFound", err)
	}
	recorder := &poolRecorder{}
	limited := newTestManager(t, recorder, &poolEvaluator{}, ManagerOptions{MaxCandidates: 2})
	if _, err := limited.Start(context.Background(), startRequestFor("run-3", "c1", "c2", "c3")); !errors.Is(err, ErrTooManyCandidates) {
		t.Fatalf("Start error = %v, want ErrTooManyCandidates", err)
	}
	if created, _ := recorder.counts(); created != 0 {
		t.Fatalf("CreateRun called %d times, want 0 before validation passes", created)
	}
}

func TestManagerDuplicateStartWhileActive(t *testing.T) {
	recorder := &poolRecorder{}
	evaluator := &poolEvaluator{gate: make(chan struct{})}
	manager := newTestManager(t, recorder, evaluator, ManagerOptions{})
	if _, err := manager.Start(context.Background(), startRequestFor("run-4", "c1")); err != nil {
		t.Fatalf("first Start: unexpected error %v", err)
	}
	if _, err := manager.Start(context.Background(), startRequestFor("run-4", "c1")); !errors.Is(err, ErrRunAlreadyActive) {
		t.Fatalf("duplicate Start error = %v, want ErrRunAlreadyActive", err)
	}
	if created, _ := recorder.counts(); created != 1 {
		t.Fatalf("CreateRun called %d times, want 1", created)
	}
	close(evaluator.gate)
	waitForState(t, manager, "run-4", RunStateCompleted)
}

func TestManagerNeverExceedsMaxParallel(t *testing.T) {
	for _, testCase := range []struct {
		name        string
		maxParallel int
	}{
		{"serial", 1},
		{"bounded pool", 3},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			evaluator := &poolEvaluator{hold: 5 * time.Millisecond}
			manager := newTestManager(t, &poolRecorder{}, evaluator, ManagerOptions{MaxParallel: testCase.maxParallel})
			if _, err := manager.Start(context.Background(), startRequestFor("run-p", "c1", "c2", "c3", "c4", "c5", "c6")); err != nil {
				t.Fatalf("Start: unexpected error %v", err)
			}
			snapshot := waitForState(t, manager, "run-p", RunStateCompleted)
			peak, evaluated := evaluator.observed()
			t.Logf("observed concurrency peak %d with MaxParallel %d", peak, testCase.maxParallel)
			if peak > testCase.maxParallel || peak < 1 {
				t.Fatalf("observed concurrency peak %d, want between 1 and %d", peak, testCase.maxParallel)
			}
			if evaluated != 6 || snapshot.Survived != 6 {
				t.Fatalf("evaluated %d with snapshot %+v, want all 6 candidates", evaluated, snapshot)
			}
		})
	}
}

func TestManagerStartCallerContextCancelDoesNotAbortRun(t *testing.T) {
	evaluator := &poolEvaluator{gate: make(chan struct{}), started: make(chan string, 1)}
	manager := newTestManager(t, &poolRecorder{}, evaluator, ManagerOptions{})
	callerCtx, cancelCaller := context.WithCancel(context.Background())
	if _, err := manager.Start(callerCtx, startRequestFor("run-5", "c1", "c2")); err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	<-evaluator.started
	cancelCaller()
	close(evaluator.gate)
	snapshot := waitForState(t, manager, "run-5", RunStateCompleted)
	if snapshot.Survived != 2 {
		t.Fatalf("snapshot = %+v, want 2 survived despite the cancelled caller context", snapshot)
	}
}

func TestManagerWaitTimesOutAndRejectsUnknownRun(t *testing.T) {
	evaluator := &poolEvaluator{gate: make(chan struct{}), started: make(chan string, 1)}
	manager := newTestManager(t, &poolRecorder{}, evaluator, ManagerOptions{})
	if _, err := manager.Wait("ghost", time.Millisecond); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Wait on unknown key = %v, want ErrRunNotFound", err)
	}
	if _, err := manager.Start(context.Background(), startRequestFor("run-6", "c1")); err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	<-evaluator.started
	if _, err := manager.Wait("run-6", 10*time.Millisecond); !errors.Is(err, ErrWaitTimeout) {
		t.Fatalf("Wait on a blocked run = %v, want ErrWaitTimeout", err)
	}
	close(evaluator.gate)
	waitForState(t, manager, "run-6", RunStateCompleted)
}
