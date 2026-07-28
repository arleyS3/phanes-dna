package dna

import (
	"strings"
	"testing"
)

// Targeted tests for the compact graph formatter and line-wise truncation.
//
// These close mutation gaps that neither the property tests nor the existing
// table tests reached: ordering comparators and the binary-search bounds in
// TruncateByTokens, which the MCP tool handlers call directly.

// The ordering contract is level first, then symbol name. Both comparators had
// surviving mutants, meaning nothing verified the order the agent receives.
func TestFormatCompactGraphOrdersByLevelThenSymbol(t *testing.T) {
	edges := []GraphCompactEdge{
		{Symbol: "Zeta", FilePath: "z.go", Level: 2, DepType: "uses"},
		{Symbol: "Alpha", FilePath: "a.go", Level: 2, DepType: "uses"},
		{Symbol: "Middle", FilePath: "m.go", Level: 1, DepType: "injects"},
		{Symbol: "Beta", FilePath: "b.go", Level: 0, DepType: "extends"},
	}

	out := FormatCompactGraph(edges)
	lines := strings.Split(strings.TrimSpace(out), "\n")

	if len(lines) != 4 {
		t.Fatalf("expected 4 grouped lines, got %d:\n%s", len(lines), out)
	}

	// Level ascending: 0, 1, then the two level-2 entries alphabetically.
	wantOrder := []string{"Beta", "Middle", "Alpha", "Zeta"}
	for i, want := range wantOrder {
		if !strings.Contains(lines[i], want) {
			t.Errorf("line %d = %q, expected it to be %s\nfull output:\n%s", i, lines[i], want, out)
		}
	}
}

// Level 0 carries no prefix; deeper levels are labelled. Without this the agent
// cannot tell a direct dependency from a transitive one.
func TestFormatCompactGraphLabelsOnlyDeeperLevels(t *testing.T) {
	out := FormatCompactGraph([]GraphCompactEdge{
		{Symbol: "Direct", FilePath: "d.go", Level: 0, DepType: "uses"},
		{Symbol: "Deep", FilePath: "p.go", Level: 3, DepType: "uses"},
	})

	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		switch {
		case strings.Contains(line, "Direct"):
			if strings.Contains(line, "L0") {
				t.Errorf("level 0 must not be labelled, got %q", line)
			}
		case strings.Contains(line, "Deep"):
			if !strings.Contains(line, "L3") {
				t.Errorf("level 3 must be labelled, got %q", line)
			}
		}
	}
}

// Several dependency types on the same symbol collapse into one sorted list.
func TestFormatCompactGraphMergesAndSortsDepTypes(t *testing.T) {
	out := FormatCompactGraph([]GraphCompactEdge{
		{Symbol: "Svc", FilePath: "s.go", Level: 0, DepType: "uses"},
		{Symbol: "Svc", FilePath: "s.go", Level: 0, DepType: "injects"},
		{Symbol: "Svc", FilePath: "s.go", Level: 0, DepType: "persists"},
	})

	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 1 {
		t.Fatalf("expected the three edges to merge into one line, got %d:\n%s", len(lines), out)
	}
	if !strings.Contains(lines[0], "injects, persists, uses") {
		t.Errorf("dependency types are not merged in sorted order: %q", lines[0])
	}
}

// Text that already fits must be returned untouched: adding a marker to a
// payload that fits would waste tokens and mislead the caller.
func TestTruncateByTokensLeavesFittingTextAlone(t *testing.T) {
	text := "aaa\nbbb"

	got := TruncateByTokens(text, 100)
	if got != text {
		t.Errorf("fitting text was modified: got %q, want %q", got, text)
	}
	if strings.Contains(got, PruneMarker) {
		t.Errorf("fitting text was marked as truncated: %q", got)
	}
}

// The largest whole-line prefix that fits, not merely one that fits. An off-by-one
// binary search still respects the ceiling, which is why the property tests
// passed while these mutants survived.
func TestTruncateByTokensKeepsTheLargestFittingPrefix(t *testing.T) {
	text := "aaa\nbbb\nccc\nddd\neee"
	allLines := strings.Split(text, "\n")

	for budget := 1; budget <= 5; budget++ {
		got := TruncateByTokens(text, budget)

		if cost := EstimateTokens(got); cost > budget {
			t.Fatalf("budget %d: result costs %d tokens: %q", budget, cost, got)
		}

		// At a large enough budget the whole text fits and is returned verbatim;
		// only an actually shortened result must carry the marker.
		if got == text {
			continue
		}
		if !strings.Contains(got, PruneMarker) {
			t.Fatalf("budget %d: truncated result carries no marker: %q", budget, got)
		}

		kept := strings.Count(strings.TrimSuffix(got, PruneMarker), "\n")
		if kept < len(allLines) {
			bigger := strings.Join(allLines[:kept+1], "\n") + "\n" + PruneMarker
			if EstimateTokens(bigger) <= budget {
				t.Errorf("budget %d: kept %d lines but %d would also fit\ngot=%q", budget, kept, kept+1, got)
			}
		}
	}
}

func TestTruncateByTokensEdgeCases(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		budget int
		want   string
	}{
		{name: "empty text yields empty", text: "", budget: 10, want: ""},
		{name: "zero budget yields empty", text: "aaa", budget: 0, want: ""},
		{name: "negative budget yields empty", text: "aaa", budget: -1, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := TruncateByTokens(tc.text, tc.budget); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// Lines with no recognized card prefix are treated as detail and must disappear
// at StageHeadersOnly, not survive until StageNamesOnly.
func TestApplyStageDropsUnknownLinesAtHeadersOnly(t *testing.T) {
	card := "F:a.go|core\nC:Thing\nsome free-form rule text"

	kept := applyStage(card, StageSignaturesOnly, nil)
	if !strings.Contains(kept, "free-form") {
		t.Errorf("unknown line should survive StageSignaturesOnly, got:\n%s", kept)
	}

	dropped := applyStage(card, StageHeadersOnly, nil)
	if strings.Contains(dropped, "free-form") {
		t.Errorf("unknown line should be dropped at StageHeadersOnly, got:\n%s", dropped)
	}
}
