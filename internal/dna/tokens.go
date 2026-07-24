package dna

import (
	"strings"
	"unicode/utf8"
)

// EstimateTokens returns a deterministic approximation of the LLM token cost of s.
//
// The estimate is max(ceil(runes/4), words):
//   - the chars/4 rule is the common heuristic for natural-language English text;
//   - the word floor keeps symbol-dense lines (signatures, identifiers, punctuation)
//     from being underestimated, which is exactly where chars/4 is too generous.
//
// It is intentionally NOT a real BPE tokenizer: budget gating only needs a value
// that is stable, reproducible and monotonic. Consequently the ceiling enforced by
// FitBudget is exact against this estimator and approximate against any specific
// model tokenizer.
func EstimateTokens(s string) int {
	if strings.TrimSpace(s) == "" {
		return 0
	}

	charEstimate := (utf8.RuneCountInString(s) + 3) / 4
	words := len(strings.Fields(s))

	if words > charEstimate {
		return words
	}
	return charEstimate
}
