package evolution

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Run lifecycle states reported by Status and persisted through a RunRecorder.
const (
	RunStateQueued    = "queued"
	RunStateRunning   = "running"
	RunStateCompleted = "completed"
	RunStateCancelled = "cancelled"
	RunStateFailed    = "failed"
)

// Terminal candidate verdicts. Any non-survived verdict is normalised to rejected.
const (
	CandidateStateSurvived = "survived"
	CandidateStateRejected = "rejected"
)

const (
	defaultMaxParallel   = 1
	defaultMaxCandidates = 50
)

// Manager lifecycle errors.
var (
	ErrRunNotFound         = errors.New("evolution run not found")
	ErrRunAlreadyActive    = errors.New("evolution run already active")
	ErrRunNotCancellable   = errors.New("evolution run is not cancellable")
	ErrManagerShutdown     = errors.New("evolution manager is shut down")
	ErrTooManyCandidates   = errors.New("evolution candidate count exceeds limit")
	ErrMissingDependency   = errors.New("evolution manager dependency is nil")
	ErrWaitTimeout         = errors.New("timed out waiting for evolution run")
	ErrInvalidStartRequest = errors.New("invalid evolution start request")
)

// RunRequest is the durable run header persisted when a run is accepted.
type RunRequest struct {
	ProjectID                                             int64
	RunKey, Language, Profile, BaseSHA256, ManifestSHA256 string
	Seed                                                  int64
	ArtifactRoot                                          string
}

// CandidateJob is the unit of work handed to an Evaluator.
type CandidateJob struct {
	RunKey, CandidateID, CanonicalSHA256 string
	Generation                           int
	Edits                                []Edit
}

// CandidateResult is the terminal verdict for a single candidate.
type CandidateResult struct {
	CandidateID, CanonicalSHA256, State string
	Rank                                int
	FitnessJSON, FailureReason          string
}

// RunRecorder persists run lifecycle state. Implementations live outside this package
// so the manager never depends on a storage engine.
type RunRecorder interface {
	CreateRun(ctx context.Context, request RunRequest) (int64, error)
	UpdateRunState(ctx context.Context, runID int64, state string) error
	SaveCandidateResult(ctx context.Context, runID int64, result CandidateResult) error
}

// Evaluator produces the fitness verdict for one candidate.
type Evaluator interface {
	Evaluate(ctx context.Context, job CandidateJob) (CandidateResult, error)
}

// ManagerOptions tunes scheduling limits. Zero values fall back to defaults.
type ManagerOptions struct {
	MaxParallel, MaxCandidates int
	Clock                      func() time.Time
}

// StartRequest asks the manager to evaluate every candidate of a loaded manifest.
type StartRequest struct {
	ProjectID    int64
	RunKey       string
	ArtifactRoot string
	Seed         int64
	Manifest     LoadedManifest
}

// RunHandle identifies an accepted run.
type RunHandle struct {
	RunID         int64
	RunKey, State string
}

// RunSnapshot is an immutable view of run progress.
type RunSnapshot struct {
	RunKey, State                          string
	Pending, Evaluated, Survived, Rejected int
	LastUpdate                             time.Time
}

// run is the shared mutable state of a single accepted run. Every field is guarded by
// Manager.mu, cancel aborts the run context, and done is closed once the run reaches a
// terminal state so waiters observe completion without polling.
type run struct {
	id                                     int64
	key, state                             string
	pending, evaluated, survived, rejected int
	lastUpdate                             time.Time
	results                                []CandidateResult
	cancel                                 context.CancelFunc
	done                                   chan struct{}
	failed                                 bool
}

// Manager schedules candidate evaluation asynchronously. It owns a lifecycle context so
// enqueued work survives the caller of Start, guards all shared state with a mutex, and
// never exceeds ManagerOptions.MaxParallel concurrent evaluations.
type Manager struct {
	recorder  RunRecorder
	evaluator Evaluator
	options   ManagerOptions
	lifecycle context.Context
	stop      context.CancelFunc
	mu        sync.Mutex
	runs      map[string]*run
	shutdown  bool
	workers   sync.WaitGroup
}

// NewManager validates dependencies and applies option defaults (MaxParallel 1,
// MaxCandidates 50, Clock time.Now). A nil recorder or evaluator is an error.
func NewManager(recorder RunRecorder, evaluator Evaluator, options ManagerOptions) (*Manager, error) {
	if recorder == nil || evaluator == nil {
		return nil, fmt.Errorf("%w: recorder and evaluator are required", ErrMissingDependency)
	}
	if options.MaxParallel < 1 {
		options.MaxParallel = defaultMaxParallel
	}
	if options.MaxCandidates < 1 {
		options.MaxCandidates = defaultMaxCandidates
	}
	if options.Clock == nil {
		options.Clock = time.Now
	}
	lifecycle, stop := context.WithCancel(context.Background())
	return &Manager{recorder: recorder, evaluator: evaluator, options: options,
		lifecycle: lifecycle, stop: stop, runs: make(map[string]*run)}, nil
}

// Status returns the current progress snapshot, or ErrRunNotFound for an unknown key.
func (m *Manager) Status(runKey string) (RunSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, found := m.runs[runKey]
	if !found {
		return RunSnapshot{}, fmt.Errorf("%w: %s", ErrRunNotFound, runKey)
	}
	return RunSnapshot{RunKey: current.key, State: current.state, Pending: current.pending,
		Evaluated: current.evaluated, Survived: current.survived, Rejected: current.rejected,
		LastUpdate: current.lastUpdate}, nil
}

// Results returns a copy of the recorded candidate results ordered by rank then candidate
// ID, or ErrRunNotFound for an unknown key.
func (m *Manager) Results(runKey string) ([]CandidateResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	current, found := m.runs[runKey]
	if !found {
		return nil, fmt.Errorf("%w: %s", ErrRunNotFound, runKey)
	}
	results := append([]CandidateResult(nil), current.results...)
	sort.Slice(results, func(i, j int) bool {
		if results[i].Rank != results[j].Rank {
			return results[i].Rank < results[j].Rank
		}
		return results[i].CandidateID < results[j].CandidateID
	})
	return results, nil
}

// candidateJobs validates a start request and maps its manifest candidates onto jobs.
// A missing run key, an empty candidate set, or more candidates than maxCandidates are
// rejected before any run header is persisted.
func candidateJobs(request StartRequest, maxCandidates int) ([]CandidateJob, error) {
	if request.RunKey == "" || len(request.Manifest.Candidates) == 0 {
		return nil, fmt.Errorf("%w: run key and candidates are required", ErrInvalidStartRequest)
	}
	if len(request.Manifest.Candidates) > maxCandidates {
		return nil, fmt.Errorf("%w: %d candidates exceed %d", ErrTooManyCandidates,
			len(request.Manifest.Candidates), maxCandidates)
	}
	jobs := make([]CandidateJob, 0, len(request.Manifest.Candidates))
	for _, candidate := range request.Manifest.Candidates {
		jobs = append(jobs, CandidateJob{RunKey: request.RunKey, CandidateID: candidate.ID,
			CanonicalSHA256: candidate.CanonicalSHA256, Generation: candidate.Generation, Edits: candidate.Edits})
	}
	return jobs, nil
}

// runHeader projects a start request onto the durable run header persisted by a
// RunRecorder when the run is accepted.
func runHeader(request StartRequest) RunRequest {
	return RunRequest{ProjectID: request.ProjectID, RunKey: request.RunKey, Language: request.Manifest.Language,
		Profile: request.Manifest.Profile, BaseSHA256: request.Manifest.BaseSHA256,
		ManifestSHA256: request.Manifest.CanonicalSHA256, Seed: request.Seed, ArtifactRoot: request.ArtifactRoot}
}

// isActive reports whether a run state still accepts progress or cancellation.
func isActive(state string) bool { return state == RunStateQueued || state == RunStateRunning }
