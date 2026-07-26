package observability

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

func TestHTTPHandler_HealthAndMetrics(t *testing.T) {
	metrics := NewMetrics()
	metrics.ObserveIndexing(150 * time.Millisecond)
	metrics.ObservePrune(dna.StageHeadersOnly)
	metrics.ObserveCache(true)
	metrics.ObserveCache(false)
	metrics.ObserveViolations([]*dna.Violation{{Rule: "repository-imports-ui"}})
	handler := NewHTTPHandler(metrics, func(context.Context) error { return nil })

	health := httptest.NewRecorder()
	handler.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if health.Code != http.StatusOK || health.Body.String() != `{"status":"ok"}` {
		t.Fatalf("unexpected health response: %d %s", health.Code, health.Body.String())
	}
	prometheus := httptest.NewRecorder()
	handler.ServeHTTP(prometheus, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, expected := range []string{"phanes_indexing_duration_seconds_count 1", `phanes_context_pruning_total{stage="headers-only"} 1`, `phanes_cache_requests_total{result="hit"} 1`, `phanes_violations_detected_total{type="repository-imports-ui"} 1`} {
		if !strings.Contains(prometheus.Body.String(), expected) {
			t.Errorf("metrics missing %q:\n%s", expected, prometheus.Body.String())
		}
	}
}
