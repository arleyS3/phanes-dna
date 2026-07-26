package dna

import (
	"strings"
	"testing"
)

const budgetFixture = "F:app/order/OrderService.java|service\n" +
	"@Service\n" +
	"C:OrderService\n" +
	" x:OrderRepository repo @Autowired\n" +
	" m:save(Order):Order @Transactional\n" +
	" m:findById(Long):Optional<Order>"

// Expected canonical output of each ladder rung for budgetFixture.
var (
	fixtureNoFields = "F:app/order/OrderService.java|service\n" +
		"@Service\n" +
		"C:OrderService\n" +
		" m:save(Order):Order @Transactional\n" +
		" m:findById(Long):Optional<Order>"

	fixtureNoMemberAnnotations = "F:app/order/OrderService.java|service\n" +
		"@Service\n" +
		"C:OrderService\n" +
		" m:save(Order):Order\n" +
		" m:findById(Long):Optional<Order>"

	fixtureSignaturesOnly = "F:app/order/OrderService.java|service\n" +
		"C:OrderService\n" +
		" m:save(Order):Order\n" +
		" m:findById(Long):Optional<Order>"

	fixtureHeadersOnly = "F:app/order/OrderService.java|service\n" +
		"C:OrderService"

	fixtureNamesOnly = "F:app/order/OrderService.java|service"
)

func TestFitBudget_FitsWithoutPruning(t *testing.T) {
	res := FitBudget(budgetFixture, 10000, "")

	if res.Stage != StageFull {
		t.Fatalf("expected StageFull, got %v", res.Stage)
	}
	if res.Text != budgetFixture {
		t.Fatalf("text must be untouched when it fits:\n%s", res.Text)
	}
	if res.Truncated {
		t.Fatal("must not report truncation when text fits")
	}
	if res.Tokens != EstimateTokens(budgetFixture) {
		t.Fatalf("Tokens=%d, want %d", res.Tokens, EstimateTokens(budgetFixture))
	}
}

func TestFitBudget_LadderStages(t *testing.T) {
	tests := []struct {
		name      string
		want      string
		wantStage PruneStage
	}{
		{name: "fields dropped first", want: fixtureNoFields, wantStage: StageNoFields},
		{name: "member annotations dropped second", want: fixtureNoMemberAnnotations, wantStage: StageNoMemberAnnotations},
		{name: "type annotations dropped third", want: fixtureSignaturesOnly, wantStage: StageSignaturesOnly},
		{name: "methods dropped fourth", want: fixtureHeadersOnly, wantStage: StageHeadersOnly},
		{name: "only file headers remain", want: fixtureNamesOnly, wantStage: StageNamesOnly},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			budget := EstimateTokens(tt.want)
			res := FitBudget(budgetFixture, budget, "")

			if res.Stage != tt.wantStage {
				t.Fatalf("stage = %v, want %v (budget %d)\n---\n%s", res.Stage, tt.wantStage, budget, res.Text)
			}
			if res.Text != tt.want {
				t.Fatalf("text mismatch at budget %d:\ngot:\n%s\nwant:\n%s", budget, res.Text, tt.want)
			}
			if res.Truncated {
				t.Fatalf("stage %v must fit without hard truncation", res.Stage)
			}
		})
	}
}

func TestFitBudget_DropsFieldsBeforeMethods(t *testing.T) {
	res := FitBudget(budgetFixture, EstimateTokens(fixtureNoFields), "")

	if strings.Contains(res.Text, " x:") {
		t.Fatalf("field lines must be gone:\n%s", res.Text)
	}
	if !strings.Contains(res.Text, " m:save(Order):Order") {
		t.Fatalf("method lines must survive the first rung:\n%s", res.Text)
	}
}

func TestFitBudget_NeverExceedsBudget(t *testing.T) {
	max := EstimateTokens(budgetFixture)
	for budget := 1; budget <= max+5; budget++ {
		res := FitBudget(budgetFixture, budget, "")
		if got := EstimateTokens(res.Text); got > budget {
			t.Fatalf("budget %d exceeded: %d tokens\n---\n%s", budget, got, res.Text)
		}
		if res.Tokens != EstimateTokens(res.Text) {
			t.Fatalf("reported tokens %d != estimated %d at budget %d", res.Tokens, EstimateTokens(res.Text), budget)
		}
	}
}

func TestFitBudget_HardTruncationIsReported(t *testing.T) {
	res := FitBudget(budgetFixture, 1, "")

	if !res.Truncated {
		t.Fatal("expected Truncated=true when even StageNamesOnly overflows")
	}
	if !strings.Contains(res.Text, PruneMarker) {
		t.Fatalf("expected %q marker in output, got %q", PruneMarker, res.Text)
	}
	if got := EstimateTokens(res.Text); got > 1 {
		t.Fatalf("hard truncation must respect the ceiling, got %d tokens: %q", got, res.Text)
	}
}

func TestFitBudget_Deterministic(t *testing.T) {
	first := FitBudget(budgetFixture, 20, "")
	for i := 0; i < 5; i++ {
		got := FitBudget(budgetFixture, 20, "")
		if got.Text != first.Text || got.Stage != first.Stage || got.Truncated != first.Truncated {
			t.Fatalf("FitBudget not deterministic on run %d: %+v vs %+v", i, got, first)
		}
	}
}

func TestFitBudget_EmptyInput(t *testing.T) {
	res := FitBudget("", 800, "")

	if res.Text != "" || res.Tokens != 0 || res.Stage != StageFull || res.Truncated {
		t.Fatalf("empty input must pass through untouched: %+v", res)
	}
}

func TestFitBudget_NonPositiveBudgetUsesDefault(t *testing.T) {
	res := FitBudget(budgetFixture, 0, "")

	if got := EstimateTokens(res.Text); got > DefaultContextBudget {
		t.Fatalf("non-positive budget must fall back to %d, got %d tokens", DefaultContextBudget, got)
	}
	if res.Stage != StageFull {
		t.Fatalf("fixture fits in the default budget, expected StageFull, got %v", res.Stage)
	}
}

func TestFitBudget_DnaCriticalPriority(t *testing.T) {
	fixtureWithCritical := "F:app/order/OrderService.java|service\n" +
		"C:OrderService\n" +
		" x:OrderRepository repo @Autowired @dna-critical\n" +
		" m:save(Order):Order @Transactional\n" +
		" m:findById(Long):Optional<Order>"

	// If we prune to NamesOnly (budget 5 tokens or less), normally the fields would be dropped.
	// But because of @dna-critical, the field line must survive.
	res := FitBudget(fixtureWithCritical, 30, "")
	if !strings.Contains(res.Text, "x:OrderRepository") {
		t.Fatalf("expected @dna-critical field to be preserved, got:\n%s", res.Text)
	}
}

func TestFitBudget_QueryRelevance(t *testing.T) {
	fixture := "F:app/order/OrderService.java|service\n" +
		"C:OrderService\n" +
		" x:OrderRepository repo @Autowired\n" +
		" m:save(Order):Order @Transactional\n" +
		" m:findById(Long):Optional<Order>"

	// Query for 'findById'. Budget is set low to enforce pruning (say 30 tokens).
	// Without query relevance, we would be in StageHeadersOnly (dropping both methods).
	// With query relevance, 'findById' should be preserved.
	res := FitBudget(fixture, 30, "find a user by id")
	if !strings.Contains(res.Text, "findById") {
		t.Fatalf("expected query-relevant method 'findById' to be preserved, got:\n%s", res.Text)
	}
}

func TestPruneStageString(t *testing.T) {
	tests := map[PruneStage]string{
		StageFull:                "full",
		StageNoFields:            "no-fields",
		StageNoMemberAnnotations: "no-member-annotations",
		StageSignaturesOnly:      "signatures-only",
		StageHeadersOnly:         "headers-only",
		StageNamesOnly:           "names-only",
	}

	for stage, want := range tests {
		if got := stage.String(); got != want {
			t.Fatalf("PruneStage(%d).String() = %q, want %q", stage, got, want)
		}
	}
}
