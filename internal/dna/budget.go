package dna

import (
	"regexp"
	"strings"
)

// DefaultContextBudget is the token ceiling applied when no budget is configured.
const DefaultContextBudget = 800

// PruneMarker is appended when even StageNamesOnly overflows the budget.
//
// It is a single rune (1 estimated token) on purpose: a longer marker such as
// "[PRUNED]" costs ~3 tokens, which would make the ceiling unachievable for very
// small budgets and turn the hard guarantee into a "best effort". The stage and
// truncation flag are reported through BudgetResult, so the caller can be explicit
// about what was withheld without spending payload tokens on it.
const PruneMarker = "…"

// PruneStage identifies a rung of the deterministic prune ladder. Stages are
// cumulative: each one also applies every effect of the stages before it.
type PruneStage int

const (
	// StageFull keeps everything.
	StageFull PruneStage = iota
	// StageNoFields drops field lines.
	StageNoFields
	// StageNoMemberAnnotations strips annotations from member lines.
	StageNoMemberAnnotations
	// StageSignaturesOnly drops type-level annotation lines.
	StageSignaturesOnly
	// StageHeadersOnly drops method lines, keeping file and type headers.
	StageHeadersOnly
	// StageNamesOnly keeps file headers only.
	StageNamesOnly
)

func (s PruneStage) String() string {
	switch s {
	case StageFull:
		return "full"
	case StageNoFields:
		return "no-fields"
	case StageNoMemberAnnotations:
		return "no-member-annotations"
	case StageSignaturesOnly:
		return "signatures-only"
	case StageHeadersOnly:
		return "headers-only"
	case StageNamesOnly:
		return "names-only"
	default:
		return "unknown"
	}
}

// BudgetResult reports the outcome of fitting card text into a token budget.
type BudgetResult struct {
	Text      string
	Tokens    int
	Stage     PruneStage
	Truncated bool
}

// memberAnnotationRe matches trailing annotations on a member line.
var memberAnnotationRe = regexp.MustCompile(`\s@[A-Za-z0-9_.$]+`)

// FitBudget reduces canonical card text until it fits budget estimated tokens,
// prioritizing symbols mentioned in the query and protected by @dna-critical.
//
// Stages are tried in fixed order and the first one that fits wins, so the same
// input and budget always yield byte-identical output. If even StageNamesOnly
// overflows, the text is hard-truncated by whole lines and PruneMarker is
// appended: EstimateTokens(result.Text) <= budget always holds.
//
// A non-positive budget falls back to DefaultContextBudget.
func FitBudget(cardText string, budget int, query string) BudgetResult {
	if budget <= 0 {
		budget = DefaultContextBudget
	}
	if strings.TrimSpace(cardText) == "" {
		return BudgetResult{Text: cardText, Tokens: 0, Stage: StageFull}
	}

	keywords := extractQueryKeywords(query)

	for stage := StageFull; stage <= StageNamesOnly; stage++ {
		text := applyStage(cardText, stage, keywords)
		if tokens := EstimateTokens(text); tokens <= budget {
			return BudgetResult{Text: text, Tokens: tokens, Stage: stage}
		}
	}

	text := hardTruncate(applyStage(cardText, StageNamesOnly, keywords), budget)
	return BudgetResult{
		Text:      text,
		Tokens:    EstimateTokens(text),
		Stage:     StageNamesOnly,
		Truncated: true,
	}
}

// applyStage filters canonical card lines for a given rung of the ladder.
func applyStage(cardText string, stage PruneStage, keywords []string) string {
	if stage == StageFull {
		return cardText
	}

	lines := strings.Split(cardText, "\n")
	kept := make([]string, 0, len(lines))

	for _, line := range lines {
		// User-defined priority: tags in comments
		if strings.Contains(line, "@dna-critical") {
			kept = append(kept, line)
			continue
		}

		// Smart pruning based on relevance (Query-aware)
		if isRelevant(line, keywords) {
			kept = append(kept, line)
			continue
		}

		switch {
		case strings.HasPrefix(line, PrefixFile):
			// File headers survive every stage.

		case stage >= StageNamesOnly:
			continue

		case strings.HasPrefix(line, PrefixField):
			if stage >= StageNoFields {
				continue
			}

		case strings.HasPrefix(line, PrefixMethod):
			if stage >= StageHeadersOnly {
				continue
			}
			if stage >= StageNoMemberAnnotations {
				line = strings.TrimRight(memberAnnotationRe.ReplaceAllString(line, ""), " ")
			}

		case strings.HasPrefix(line, PrefixAnnotations):
			if stage >= StageSignaturesOnly {
				continue
			}

		case strings.HasPrefix(line, PrefixType), strings.HasPrefix(line, PrefixFunc):
			// Type and function headers survive until StageNamesOnly.

		default:
			// Unknown lines (e.g. rule text) are treated as detail.
			if stage >= StageHeadersOnly {
				continue
			}
		}

		kept = append(kept, line)
	}

	return strings.Join(kept, "\n")
}

// hardTruncate keeps the largest whole-line prefix that fits once PruneMarker is
// appended. Binary search is valid because token cost grows monotonically with
// the number of lines kept.
func hardTruncate(text string, budget int) string {
	lines := strings.Split(text, "\n")

	best := PruneMarker
	lo, hi := 0, len(lines)

	for lo <= hi {
		mid := (lo + hi) / 2
		candidate := strings.Join(lines[:mid], "\n")
		if candidate != "" {
			candidate += "\n"
		}
		candidate += PruneMarker

		if EstimateTokens(candidate) <= budget {
			best = candidate
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}

	return best
}

// extractQueryKeywords extracts relevant search keywords from the query.
func extractQueryKeywords(query string) []string {
	if query == "" {
		return nil
	}
	words := strings.FieldsFunc(strings.ToLower(query), func(r rune) bool {
		return r == ' ' || r == '-' || r == '_' || r == '/' || r == '\\' || r == '.' || r == ',' || r == '(' || r == ')' || r == ':' || r == '?' || r == '!' || r == '"' || r == '\''
	})

	stopWords := map[string]bool{
		"the": true, "a": true, "an": true, "and": true, "or": true, "but": true, "if": true, "then": true,
		"in": true, "on": true, "at": true, "to": true, "for": true, "with": true, "by": true, "about": true,
		"of": true, "from": true, "show": true, "me": true, "find": true, "get": true, "search": true,
		"list": true, "how": true, "does": true, "work": true, "what": true, "why": true, "where": true,
		"who": true, "which": true, "is": true, "are": true, "was": true, "were": true, "be": true,
		"been": true, "have": true, "has": true, "had": true, "do": true, "doesnt": true, "dont": true,
		"query": true, "symbols": true, "classes": true, "methods": true,
	}

	var keywords []string
	for _, w := range words {
		if len(w) >= 3 && !stopWords[w] {
			keywords = append(keywords, w)
		}
	}
	return keywords
}

// isRelevant reports if a line contains any query keywords.
func isRelevant(line string, keywords []string) bool {
	if len(keywords) == 0 {
		return false
	}
	lowerLine := strings.ToLower(line)
	for _, kw := range keywords {
		if strings.Contains(lowerLine, kw) {
			return true
		}
	}
	return false
}

