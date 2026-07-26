package evolution

import (
	"context"
	"errors"
	"testing"
	"time"
)

// rejectingEvaluator fails exactly one candidate and lets every other one survive.
type rejectingEvaluator struct {
	poolEvaluator
	failing, reason string
}

func (f *rejectingEvaluator) Evaluate(ctx context.Context, job CandidateJob) (CandidateResult, error) {
	if job.CandidateID == f.failing {
		return CandidateResult{}, errors.New(f.reason)
	}
	return f.poolEvaluator.Evaluate(ctx, job)
}

// failingSaveRecorder accepts the run header but never persists a candidate result.
type failingSaveRecorder struct {
	poolRecorder
}

func (f *failingSaveRecorder) SaveCandidateResult(context.Context, int64, CandidateResult) error {
	return errors.New("disk full")
}

func TestManagerCancelStopsRemainingCandidates(t *testing.T) {
	evaluator := &poolEvaluator{gate: make(chan struct{}), started: make(chan string, 4)}
	manager := newTestManager(t, &poolRecorder{}, evaluator, ManagerOptions{MaxParallel: 1})
	if _, err := manager.Start(context.Background(), startRequestFor("run-c1", "c1", "c2", "c3", "c4")); err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	select {
	case <-evaluator.started:
	case <-time.After(5 * time.Second):
		t.Fatal("evaluator never started the first candidate")
	}
	if err := manager.Cancel("run-c1"); err != nil {
		t.Fatalf("Cancel: unexpected error %v", err)
	}
	snapshot := waitForState(t, manager, "run-c1", RunStateCancelled)
	_, evaluated := evaluator.observed()
	if evaluated != 1 {
		t.Fatalf("evaluator saw %d candidates, want only the in-flight one", evaluated)
	}
	if snapshot.Evaluated >= 4 {
		t.Fatalf("cancelled snapshot = %+v, want fewer than 4 evaluated", snapshot)
	}
	if err := manager.Cancel("run-c1"); !errors.Is(err, ErrRunNotCancellable) {
		t.Fatalf("Cancel on a finished run = %v, want ErrRunNotCancellable", err)
	}
}

func TestManagerCancelRejectsUnknownRunKey(t *testing.T) {
	manager := newTestManager(t, &poolRecorder{}, &poolEvaluator{}, ManagerOptions{})
	if err := manager.Cancel("ghost"); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("Cancel = %v, want ErrRunNotFound", err)
	}
}

func TestManagerShutdownDrainsAndBlocksNewRuns(t *testing.T) {
	evaluator := &poolEvaluator{gate: make(chan struct{}), started: make(chan string, 1)}
	manager := newTestManager(t, &poolRecorder{}, evaluator, ManagerOptions{})
	if _, err := manager.Start(context.Background(), startRequestFor("run-c2", "c1", "c2")); err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	<-evaluator.started
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := manager.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: unexpected error %v", err)
	}
	snapshot, err := manager.Status("run-c2")
	if err != nil {
		t.Fatalf("Status after Shutdown: unexpected error %v", err)
	}
	if isActive(snapshot.State) {
		t.Fatalf("Status after Shutdown = %+v, want a drained terminal state", snapshot)
	}
	if _, err := manager.Start(context.Background(), startRequestFor("run-c3", "c1")); !errors.Is(err, ErrManagerShutdown) {
		t.Fatalf("Start after Shutdown = %v, want ErrManagerShutdown", err)
	}
}

func TestManagerEvaluatorErrorRejectsOnlyThatCandidate(t *testing.T) {
	evaluator := &rejectingEvaluator{failing: "c2", reason: "javac exit 1"}
	manager := newTestManager(t, &poolRecorder{}, evaluator, ManagerOptions{})
	if _, err := manager.Start(context.Background(), startRequestFor("run-c4", "c1", "c2", "c3")); err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	snapshot := waitForState(t, manager, "run-c4", RunStateCompleted)
	if snapshot.Survived != 2 || snapshot.Rejected != 1 {
		t.Fatalf("snapshot = %+v, want 2 survived / 1 rejected and a completed run", snapshot)
	}
	results, err := manager.Results("run-c4")
	if err != nil {
		t.Fatalf("Results: unexpected error %v", err)
	}
	var rejected CandidateResult
	for _, result := range results {
		if result.State == CandidateStateRejected {
			rejected = result
		}
	}
	if rejected.CandidateID != "c2" || rejected.FailureReason != "javac exit 1" ||
		rejected.CanonicalSHA256 != "canonical-c2" {
		t.Fatalf("rejected result = %+v, want c2 with the evaluator failure reason", rejected)
	}
}

func TestManagerRecorderSaveFailureMarksRunFailed(t *testing.T) {
	manager := newTestManager(t, &failingSaveRecorder{}, &poolEvaluator{}, ManagerOptions{})
	if _, err := manager.Start(context.Background(), startRequestFor("run-c5", "c1")); err != nil {
		t.Fatalf("Start: unexpected error %v", err)
	}
	snapshot := waitForState(t, manager, "run-c5", RunStateFailed)
	if snapshot.Evaluated != 1 || snapshot.Survived != 1 {
		t.Fatalf("snapshot = %+v, want the surviving candidate still accounted for on a failed run", snapshot)
	}
}
