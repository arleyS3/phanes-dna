package dna

import (
	"strings"
	"testing"
)

// Query-aware pruning tests.
//
// FitBudget preserves lines that match the query even when the current prune
// stage would drop them. That behavior is a product feature, and mutation
// testing showed it had no verification at all: 23 mutants survived inside
// budget.go, 14 of them in the separator set of extractQueryKeywords alone.
//
// Properties could not catch these: dropping a separator, or flipping the
// stop-word check, still yields output that respects the token ceiling, stays
// deterministic and keeps the ladder monotonic. Only assertions about the
// specific behavior notice.

// Every separator listed in extractQueryKeywords must actually split. Each of
// these had a surviving mutant.
func TestExtractQueryKeywordsSplitsOnEverySeparator(t *testing.T) {
	separators := []struct {
		name  string
		query string
	}{
		{"space", "order service"},
		{"hyphen", "order-service"},
		{"underscore", "order_service"},
		{"slash", "order/service"},
		{"backslash", `order\service`},
		{"dot", "order.service"},
		{"comma", "order,service"},
		{"open paren", "order(service"},
		{"close paren", "order)service"},
		{"colon", "order:service"},
		{"question mark", "order?service"},
		{"exclamation mark", "order!service"},
		{"double quote", `order"service`},
		{"single quote", "order'service"},
	}

	for _, tc := range separators {
		t.Run(tc.name, func(t *testing.T) {
			got := extractQueryKeywords(tc.query)

			if len(got) != 2 {
				t.Fatalf("expected the %s to split %q into 2 keywords, got %v", tc.name, tc.query, got)
			}
			if got[0] != "order" || got[1] != "service" {
				t.Errorf("expected [order service], got %v", got)
			}
		})
	}
}

type keywordCase struct {
	name  string
	query string
	want  []string
}

// keywordCases is extracted from the test body to stay under the project's
// max_function_lines threshold.
func keywordCases() []keywordCase {
	return []keywordCase{
		{
			name:  "empty query yields no keywords",
			query: "",
			want:  nil,
		},
		{
			// Boundary: the rule is len >= 3, so a 2-rune word is dropped and a
			// 3-rune word is kept.
			name:  "words shorter than three characters are dropped",
			query: "ab abc",
			want:  []string{"abc"},
		},
		{
			name:  "stop words are dropped",
			query: "show me the order",
			want:  []string{"order"},
		},
		{
			name:  "keywords are lowercased",
			query: "OrderService",
			want:  []string{"orderservice"},
		},
		{
			name:  "a query of only stop words yields nothing",
			query: "how does the search work",
			want:  nil,
		},
	}
}

// assertKeywords keeps block nesting within max_nesting_depth.
func assertKeywords(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("keyword %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestExtractQueryKeywordsFiltering(t *testing.T) {
	for _, tc := range keywordCases() {
		t.Run(tc.name, func(t *testing.T) {
			assertKeywords(t, extractQueryKeywords(tc.query), tc.want)
		})
	}
}

func TestIsRelevant(t *testing.T) {
	tests := []struct {
		name     string
		line     string
		keywords []string
		want     bool
	}{
		{
			name:     "no keywords means nothing is relevant",
			line:     " m:save(Order):Order",
			keywords: nil,
			want:     false,
		},
		{
			name:     "matching keyword is relevant",
			line:     " m:save(Order):Order",
			keywords: []string{"save"},
			want:     true,
		},
		{
			name:     "match is case insensitive",
			line:     " m:Save(Order):Order",
			keywords: []string{"save"},
			want:     true,
		},
		{
			name:     "non-matching keyword is not relevant",
			line:     " m:save(Order):Order",
			keywords: []string{"delete"},
			want:     false,
		},
		{
			name:     "any one of several keywords is enough",
			line:     " m:save(Order):Order",
			keywords: []string{"delete", "order"},
			want:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRelevant(tc.line, tc.keywords); got != tc.want {
				t.Errorf("isRelevant(%q, %v) = %v, want %v", tc.line, tc.keywords, got, tc.want)
			}
		})
	}
}

// The point of query-aware pruning: a line the stage would drop survives when it
// matches the query.
func TestApplyStageKeepsQueryRelevantLines(t *testing.T) {
	card := "F:app/OrderService.java|service\n" +
		"@Service\n" +
		"C:OrderService\n" +
		" x:OrderRepository repo @Autowired\n" +
		" m:save(Order):Order @Transactional\n" +
		" m:delete(long):void"

	// StageHeadersOnly drops every method line...
	withoutQuery := applyStage(card, StageHeadersOnly, nil)
	if strings.Contains(withoutQuery, "m:save") {
		t.Fatalf("StageHeadersOnly should drop method lines, got:\n%s", withoutQuery)
	}

	// ...unless the caller asked about one of them.
	withQuery := applyStage(card, StageHeadersOnly, extractQueryKeywords("save"))
	if !strings.Contains(withQuery, "m:save") {
		t.Errorf("a query-relevant method line was dropped, got:\n%s", withQuery)
	}
	if strings.Contains(withQuery, "m:delete") {
		t.Errorf("an irrelevant method line survived StageHeadersOnly, got:\n%s", withQuery)
	}
}

// @dna-critical outranks the ladder entirely, at every stage.
func TestApplyStageAlwaysKeepsCriticalLines(t *testing.T) {
	card := "F:a.go|core\n" +
		"C:Thing\n" +
		" x:Dep dep @dna-critical\n" +
		" m:plain():void"

	for stage := StageFull; stage <= StageNamesOnly; stage++ {
		got := applyStage(card, stage, nil)
		if !strings.Contains(got, "@dna-critical") {
			t.Errorf("stage %v dropped a @dna-critical line, got:\n%s", stage, got)
		}
	}
}

// Every rung must have a distinct, stable name: the name is what the response
// discloses to the agent, so a wrong one silently misreports what was withheld.
func TestPruneStageNames(t *testing.T) {
	want := map[PruneStage]string{
		StageFull:                "full",
		StageNoFields:            "no-fields",
		StageNoMemberAnnotations: "no-member-annotations",
		StageSignaturesOnly:      "signatures-only",
		StageHeadersOnly:         "headers-only",
		StageNamesOnly:           "names-only",
	}

	for stage, name := range want {
		if got := stage.String(); got != name {
			t.Errorf("stage %d name = %q, want %q", stage, got, name)
		}
	}
	if got := PruneStage(99).String(); got != "unknown" {
		t.Errorf("out-of-range stage name = %q, want %q", got, "unknown")
	}
}

// hardTruncate must return the LARGEST whole-line prefix that fits, not merely
// something that fits. A binary search that is off by one still respects the
// ceiling, which is why the property tests could not catch it.
func TestHardTruncateKeepsTheLargestFittingPrefix(t *testing.T) {
	// Four lines of one short word each: token cost grows predictably.
	text := "aaa\nbbb\nccc\nddd"

	for budget := 1; budget <= 6; budget++ {
		got := hardTruncate(text, budget)

		if cost := EstimateTokens(got); cost > budget {
			t.Fatalf("budget %d: result costs %d tokens\n%q", budget, cost, got)
		}
		if !strings.Contains(got, PruneMarker) {
			t.Fatalf("budget %d: result carries no truncation marker: %q", budget, got)
		}

		// Adding one more line must not have fit, otherwise a larger prefix was
		// available and the search stopped early.
		keptLines := strings.Count(strings.TrimSuffix(got, PruneMarker), "\n")
		allLines := strings.Split(text, "\n")
		if keptLines < len(allLines) {
			bigger := strings.Join(allLines[:keptLines+1], "\n") + "\n" + PruneMarker
			if EstimateTokens(bigger) <= budget {
				t.Errorf("budget %d: kept %d lines but %d would also fit\ngot=%q\nbigger=%q",
					budget, keptLines, keptLines+1, got, bigger)
			}
		}
	}
}
