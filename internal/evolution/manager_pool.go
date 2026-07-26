package evolution

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Start validates the request, records the run header through the recorder, enqueues the
// candidates, and returns without waiting for any evaluation. Background work runs under
// the manager lifecycle context, so cancelling ctx after Start does not abort the run.
// A run key that is still queued or running is rejected with ErrRunAlreadyActive.
func (m *Manager) Start(ctx context.Context, request StartRequest) (RunHandle, error) {
	jobs, err := candidateJobs(request, m.options.MaxCandidates)
	if err != nil {
		return RunHandle{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shutdown {
		return RunHandle{}, fmt.Errorf("%w: run %s rejected", ErrManagerShutdown, request.RunKey)
	}
	if existing, found := m.runs[request.RunKey]; found && isActive(existing.state) {
		return RunHandle{}, fmt.Errorf("%w: %s", ErrRunAlreadyActive, request.RunKey)
	}
	runID, err := m.recorder.CreateRun(ctx, runHeader(request))
	if err != nil {
		return RunHandle{}, fmt.Errorf("create evolution run %s: %w", request.RunKey, err)
	}
	runCtx, cancel := context.WithCancel(m.lifecycle)
	current := &run{id: runID, key: request.RunKey, state: RunStateQueued, pending: len(jobs),
		lastUpdate: m.options.Clock(), cancel: cancel, done: make(chan struct{})}
	m.runs[request.RunKey] = current
	m.workers.Add(1)
	go m.execute(runCtx, current, jobs)
	return RunHandle{RunID: runID, RunKey: request.RunKey, State: RunStateQueued}, nil
}

// Wait blocks until the run reaches a terminal state, returning ErrWaitTimeout instead of
// hanging when the timeout elapses.
func (m *Manager) Wait(runKey string, timeout time.Duration) (RunSnapshot, error) {
	m.mu.Lock()
	current, found := m.runs[runKey]
	m.mu.Unlock()
	if !found {
		return RunSnapshot{}, fmt.Errorf("%w: %s", ErrRunNotFound, runKey)
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-current.done:
		return m.Status(runKey)
	case <-timer.C:
		return RunSnapshot{}, fmt.Errorf("%w: %s after %s", ErrWaitTimeout, runKey, timeout)
	}
}

// execute drives one run to a terminal state. Candidates are dispatched through a token
// pool of MaxParallel slots, so at most that many evaluations are in flight at once. The
// token is acquired before the context check on purpose: a cancellation that lands inside
// the dispatch window releases the token and stops the loop instead of starting more work.
func (m *Manager) execute(ctx context.Context, current *run, jobs []CandidateJob) {
	defer m.workers.Done()
	defer close(current.done)
	m.setState(current, RunStateRunning)
	tokens := make(chan struct{}, m.options.MaxParallel)
	var group sync.WaitGroup
	for _, job := range jobs {
		tokens <- struct{}{}
		if ctx.Err() != nil {
			<-tokens
			break
		}
		group.Add(1)
		go func(job CandidateJob) {
			defer group.Done()
			defer func() { <-tokens }()
			m.evaluate(ctx, current, job)
		}(job)
	}
	group.Wait()
	m.setState(current, m.finalState(ctx, current))
}

// evaluate runs one candidate, normalises its verdict, persists it, and folds the result
// into the run counters. An evaluator error rejects only that candidate; a recorder save
// failure marks the whole run as failed.
func (m *Manager) evaluate(ctx context.Context, current *run, job CandidateJob) {
	result, err := m.evaluator.Evaluate(ctx, job)
	if err != nil {
		result = CandidateResult{FailureReason: err.Error()}
	}
	result.CandidateID, result.CanonicalSHA256 = job.CandidateID, job.CanonicalSHA256
	if result.State != CandidateStateSurvived {
		result.State = CandidateStateRejected
	}
	if saveErr := m.recorder.SaveCandidateResult(ctx, current.id, result); saveErr != nil {
		m.markFailed(current)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	current.results = append(current.results, result)
	current.evaluated++
	if current.pending > 0 {
		current.pending--
	}
	if result.State == CandidateStateSurvived {
		current.survived++
	} else {
		current.rejected++
	}
	current.lastUpdate = m.options.Clock()
}

// setState publishes a run state and persists it. A failed transition of a still-active
// state marks the run as failed so the terminal state reflects the storage error.
func (m *Manager) setState(current *run, state string) {
	m.mu.Lock()
	current.state, current.lastUpdate = state, m.options.Clock()
	runID := current.id
	m.mu.Unlock()
	// Terminal states must persist even after the lifecycle context is cancelled.
	if err := m.recorder.UpdateRunState(context.WithoutCancel(m.lifecycle), runID, state); err != nil && isActive(state) {
		m.markFailed(current)
	}
}

// finalState resolves the terminal state precedence: cancellation wins over a recorded
// failure, and a failure wins over completion.
func (m *Manager) finalState(ctx context.Context, current *run) string {
	m.mu.Lock()
	failed := current.failed
	m.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		return RunStateCancelled
	case failed:
		return RunStateFailed
	default:
		return RunStateCompleted
	}
}

// markFailed records that the run must finish in the failed state.
func (m *Manager) markFailed(current *run) {
	m.mu.Lock()
	current.failed = true
	m.mu.Unlock()
}
