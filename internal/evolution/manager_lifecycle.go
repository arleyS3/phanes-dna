package evolution

import (
	"context"
	"fmt"
)

// Cancel stops an active run so the dispatch loop starts no further candidates and the
// run settles in the cancelled state. Finished runs return ErrRunNotCancellable and
// unknown keys return ErrRunNotFound.
func (m *Manager) Cancel(runKey string) error {
	m.mu.Lock()
	current, found := m.runs[runKey]
	if !found {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrRunNotFound, runKey)
	}
	if !isActive(current.state) {
		m.mu.Unlock()
		return fmt.Errorf("%w: %s is %s", ErrRunNotCancellable, runKey, current.state)
	}
	cancel := current.cancel
	m.mu.Unlock()
	cancel()
	return nil
}

// Shutdown rejects new runs with ErrManagerShutdown, cancels in-flight jobs through the
// lifecycle context, and drains the workers within ctx. A drain that outlives ctx returns
// the context error so callers can escalate instead of blocking forever.
func (m *Manager) Shutdown(ctx context.Context) error {
	m.mu.Lock()
	m.shutdown = true
	m.mu.Unlock()
	m.stop()
	drained := make(chan struct{})
	go func() {
		m.workers.Wait()
		close(drained)
	}()
	select {
	case <-drained:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("drain evolution workers: %w", ctx.Err())
	}
}
