package observability

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

type Metrics struct {
	mu               sync.RWMutex
	indexCount       uint64
	indexDurationSum float64
	prunes           map[string]uint64
	cacheHits        uint64
	cacheMisses      uint64
	violations       map[string]uint64
}

func NewMetrics() *Metrics {
	return &Metrics{prunes: make(map[string]uint64), violations: make(map[string]uint64)}
}

var defaultMetrics = NewMetrics()

func Default() *Metrics { return defaultMetrics }

func (m *Metrics) ObserveIndexing(duration time.Duration) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.indexCount++
	m.indexDurationSum += duration.Seconds()
}

func (m *Metrics) ObservePrune(stage dna.PruneStage) {
	if m == nil || stage == dna.StageFull {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prunes[stage.String()]++
}

func (m *Metrics) ObserveCache(hit bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if hit {
		m.cacheHits++
	} else {
		m.cacheMisses++
	}
}

func (m *Metrics) ObserveViolations(violations []*dna.Violation) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, violation := range violations {
		if violation != nil {
			m.violations[violation.Rule]++
		}
	}
}

func (m *Metrics) Prometheus() string {
	if m == nil {
		return ""
	}
	m.mu.RLock()
	defer m.mu.RUnlock()

	var out strings.Builder
	out.WriteString("# HELP phanes_indexing_duration_seconds Duration of completed indexing runs.\n")
	out.WriteString("# TYPE phanes_indexing_duration_seconds summary\n")
	fmt.Fprintf(&out, "phanes_indexing_duration_seconds_sum %s\n", formatFloat(m.indexDurationSum))
	fmt.Fprintf(&out, "phanes_indexing_duration_seconds_count %d\n", m.indexCount)
	out.WriteString("# HELP phanes_context_pruning_total Context responses that required a pruning stage.\n")
	out.WriteString("# TYPE phanes_context_pruning_total counter\n")
	for stage, count := range m.prunes {
		fmt.Fprintf(&out, "phanes_context_pruning_total{stage=%q} %d\n", prometheusLabel(stage), count)
	}
	out.WriteString("# HELP phanes_cache_requests_total Predictive-context cache lookups by result.\n")
	out.WriteString("# TYPE phanes_cache_requests_total counter\n")
	fmt.Fprintf(&out, "phanes_cache_requests_total{result=\"hit\"} %d\n", m.cacheHits)
	fmt.Fprintf(&out, "phanes_cache_requests_total{result=\"miss\"} %d\n", m.cacheMisses)
	out.WriteString("# HELP phanes_violations_detected_total Architecture violations observed by rule type.\n")
	out.WriteString("# TYPE phanes_violations_detected_total counter\n")
	for rule, count := range m.violations {
		fmt.Fprintf(&out, "phanes_violations_detected_total{type=%q} %d\n", prometheusLabel(rule), count)
	}
	return out.String()
}

func NewHTTPHandler(metrics *Metrics, health func(context.Context) error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if health != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := health(ctx); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":"unhealthy"}`))
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(metrics.Prometheus()))
	})
	return mux
}

func formatFloat(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

func prometheusLabel(value string) string {
	return strings.NewReplacer("\\", "\\\\", "\n", "\\n", "\"", "\\\"").Replace(value)
}
