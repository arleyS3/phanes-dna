package dna

import (
	"strings"
	"testing"
)

// Ring 6 — invariants over the token budget.
//
// WHY FUZZ HERE INSTEAD OF MORE TABLE TESTS: an example test proves one point;
// a property proves a space. The budget path is pure, deterministic and its
// contract is a hard inequality, which is exactly the shape a fuzzer can attack.
// Measured motivation: internal/dna held 52 surviving mutants at 82% line
// coverage, 23 of them inside budget.go.
//
// These functions also run as ordinary unit tests over the seed corpus during
// `go test`, so they contribute coverage and kill mutants without anyone having
// to pass -fuzz.

// seedCards are canonical symbol cards plus the degenerate shapes that broke
// naive implementations: empty text, whitespace only, a single marker, CRLF, and
// multi-byte runes (the estimator counts runes, not bytes).
var seedCards = []string{
	"",
	" ",
	"\n",
	"…",
	"F:app/order/OrderService.java|service\n@Service\nC:OrderService\n x:OrderRepository repo @Autowired\n m:save(Order):Order @Transactional",
	"F:a.go|domain\nf:Do(int):error",
	"F:x.go|ui\r\nC:X\r\n m:m()",
	"F:ñ.go|dominio\nC:Órdenes\n x:configuración cfg\n m:guardar(Pedido):Pedido",
	"F:big.go|store\nC:Big\n m:one()\n m:two()\n m:three()\n m:four()\n m:five()",
	"F:c.go|core\nC:C @dna-critical\n m:keep() @dna-critical",
	"line with no known prefix at all",
}

var seedBudgets = []int{-5, 0, 1, 2, 3, 7, 40, 800}

// THE core guarantee of the product: a response never exceeds the ceiling. Every
// other budget behavior is negotiable; this one is not.
func FuzzFitBudgetNeverExceedsCeiling(f *testing.F) {
	for _, card := range seedCards {
		for _, budget := range seedBudgets {
			f.Add(card, budget, "")
			f.Add(card, budget, "order service")
		}
	}

	f.Fuzz(func(t *testing.T, cardText string, budget int, query string) {
		result := FitBudget(cardText, budget, query)

		effective := budget
		if effective <= 0 {
			effective = DefaultContextBudget
		}

		// Empty input is returned verbatim and costs nothing, so the ceiling is
		// trivially respected; anything else must fit.
		got := EstimateTokens(result.Text)
		if got > effective {
			t.Fatalf("budget exceeded: EstimateTokens(result)=%d > budget=%d\nstage=%v truncated=%v\ninput=%q\nresult=%q",
				got, effective, result.Stage, result.Truncated, cardText, result.Text)
		}
	})
}

// The reported token count must match the returned text. A caller that trusts
// result.Tokens for accounting would silently drift otherwise.
func FuzzFitBudgetReportsItsOwnCost(f *testing.F) {
	for _, card := range seedCards {
		f.Add(card, 40, "")
	}

	f.Fuzz(func(t *testing.T, cardText string, budget int, query string) {
		result := FitBudget(cardText, budget, query)

		if actual := EstimateTokens(result.Text); result.Tokens != actual {
			t.Fatalf("reported Tokens=%d but the text costs %d\ninput=%q\nresult=%q",
				result.Tokens, actual, cardText, result.Text)
		}
		if result.Stage < StageFull || result.Stage > StageNamesOnly {
			t.Fatalf("stage %d is outside the ladder\ninput=%q", result.Stage, cardText)
		}
		if result.Stage.String() == "unknown" {
			t.Fatalf("stage %d has no name\ninput=%q", result.Stage, cardText)
		}
	})
}

// Determinism is what makes the budget auditable: the same input and budget must
// produce byte-identical output, or a disclosed prune stage means nothing.
func FuzzFitBudgetIsDeterministic(f *testing.F) {
	for _, card := range seedCards {
		f.Add(card, 40, "save order")
	}

	f.Fuzz(func(t *testing.T, cardText string, budget int, query string) {
		first := FitBudget(cardText, budget, query)
		second := FitBudget(cardText, budget, query)

		if first.Text != second.Text || first.Tokens != second.Tokens ||
			first.Stage != second.Stage || first.Truncated != second.Truncated {
			t.Fatalf("FitBudget is not deterministic\ninput=%q budget=%d query=%q\nfirst=%#v\nsecond=%#v",
				cardText, budget, query, first, second)
		}
	})
}

// The ladder must actually descend: a later rung may never cost MORE tokens than
// an earlier one. If it could, the search in FitBudget would be unsound — it
// returns the FIRST stage that fits and never reconsiders.
func FuzzPruneLadderIsMonotonic(f *testing.F) {
	for _, card := range seedCards {
		f.Add(card, "")
		f.Add(card, "order")
	}

	f.Fuzz(func(t *testing.T, cardText string, query string) {
		keywords := extractQueryKeywords(query)

		previous := -1
		for stage := StageFull; stage <= StageNamesOnly; stage++ {
			cost := EstimateTokens(applyStage(cardText, stage, keywords))
			if previous >= 0 && cost > previous {
				t.Fatalf("stage %v costs %d tokens, more than the previous stage's %d\ninput=%q query=%q",
					stage, cost, previous, cardText, query)
			}
			previous = cost
		}
	})
}

// Truncation must be honest: the marker is the only signal a caller has that
// detail was dropped.
func FuzzFitBudgetFlagsTruncation(f *testing.F) {
	for _, card := range seedCards {
		f.Add(card, 1, "")
		f.Add(card, 2, "")
	}

	f.Fuzz(func(t *testing.T, cardText string, budget int, query string) {
		result := FitBudget(cardText, budget, query)

		if result.Truncated && !strings.Contains(result.Text, PruneMarker) {
			t.Fatalf("result claims truncation but carries no %q marker\ninput=%q\nresult=%q",
				PruneMarker, cardText, result.Text)
		}
	})
}

// TruncateByTokens shares the ceiling contract with FitBudget and is called
// directly by the MCP tool handlers, so it gets its own property.
func FuzzTruncateByTokensRespectsCeiling(f *testing.F) {
	for _, card := range seedCards {
		for _, budget := range seedBudgets {
			f.Add(card, budget)
		}
	}

	f.Fuzz(func(t *testing.T, text string, budget int) {
		out := TruncateByTokens(text, budget)

		if budget <= 0 {
			if out != "" {
				t.Fatalf("non-positive budget must yield empty output, got %q", out)
			}
			return
		}
		if got := EstimateTokens(out); got > budget {
			t.Fatalf("TruncateByTokens exceeded the ceiling: %d > %d\ninput=%q\nresult=%q",
				got, budget, text, out)
		}
	})
}
