package dna

import (
	"strings"
	"testing"
)

func TestFormatCompactGraph_GroupsBySymbolAndDepType(t *testing.T) {
	edges := []GraphCompactEdge{
		{Symbol: "OrderService", FilePath: "svc/OrderService.java", DepType: "injects", Level: 0},
		{Symbol: "OrderService", FilePath: "svc/OrderService.java", DepType: "extends", Level: 0},
		{Symbol: "OrderService", FilePath: "svc/OrderService.java", DepType: "uses", Level: 0},
		{Symbol: "OrderReport", FilePath: "rpt/OrderReport.java", DepType: "persists", Level: 0},
	}

	out := FormatCompactGraph(edges)

	if !strings.Contains(out, "OrderService") {
		t.Errorf("expected OrderService in output, got:\n%s", out)
	}
	if !strings.Contains(out, "OrderReport") {
		t.Errorf("expected OrderReport in output, got:\n%s", out)
	}
	if !strings.Contains(out, "injects") {
		t.Errorf("expected injects dep_type in output, got:\n%s", out)
	}
	if !strings.Contains(out, "persists") {
		t.Errorf("expected persists dep_type in output, got:\n%s", out)
	}

	// Should be exactly 2 lines (2 unique symbols)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d:\n%s", len(lines), out)
	}

	// OrderService line (2nd, sorted alphabetically) should list all dep_types
	orderServiceLine := lines[1]
	if !strings.Contains(orderServiceLine, "injects") || !strings.Contains(orderServiceLine, "extends") || !strings.Contains(orderServiceLine, "uses") {
		t.Errorf("OrderService line should list all dep_types, got:\n%s", orderServiceLine)
	}
}

func TestFormatCompactGraph_IncludesLevelForNonZeroLevels(t *testing.T) {
	edges := []GraphCompactEdge{
		{Symbol: "RootCaller", FilePath: "caller.go", DepType: "uses", Level: 1},
		{Symbol: "TransitiveCaller", FilePath: "trans.go", DepType: "injects", Level: 2},
	}

	out := FormatCompactGraph(edges)

	if !strings.Contains(out, "L1 RootCaller") {
		t.Errorf("expected L1 prefix for Level=1 edge, got:\n%s", out)
	}
	if !strings.Contains(out, "L2 TransitiveCaller") {
		t.Errorf("expected L2 prefix for Level=2 edge, got:\n%s", out)
	}
}

func TestFormatCompactGraph_Empty(t *testing.T) {
	out := FormatCompactGraph(nil)
	if out != "" {
		t.Errorf("expected empty string for nil edges, got: %q", out)
	}
	out = FormatCompactGraph([]GraphCompactEdge{})
	if out != "" {
		t.Errorf("expected empty string for empty edges, got: %q", out)
	}
}

func TestFormatCompactGraph_SingleEdge(t *testing.T) {
	edges := []GraphCompactEdge{
		{Symbol: "Svc", FilePath: "file.go", DepType: "injects", Level: 0},
	}
	out := FormatCompactGraph(edges)
	want := "Svc (file.go) → injects"
	if out != want {
		t.Errorf("got:\n%q\nwant:\n%q", out, want)
	}
}

func TestTruncateGraphOutput_TruncatesWhenOverBudget(t *testing.T) {
	text := "Line1\nLine2\nLine3\nLine4\n"
	// Very small budget — should truncate
	truncated := TruncateByTokens(text, 3)
	if len(truncated) >= len(text) {
		t.Errorf("expected truncation, got:\n%s", truncated)
	}
	if !strings.HasSuffix(truncated, "…") {
		t.Errorf("expected PruneMarker suffix, got:\n%s", truncated)
	}
}

func TestTruncateGraphOutput_FitsWhenUnderBudget(t *testing.T) {
	text := "Short text"
	truncated := TruncateByTokens(text, 200)
	if truncated != text {
		t.Errorf("expected no truncation, got: %q", truncated)
	}
}

func TestTruncateGraphOutput_EmptyInput(t *testing.T) {
	if got := TruncateByTokens("", 100); got != "" {
		t.Errorf("expected empty, got %q", got)
	}
}
