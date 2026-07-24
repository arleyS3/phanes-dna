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

// FitBudget reduces canonical card text until it fits budget estimated tokens.
//
// Stages are tried in fixed order and the first one that fits wins, so the same
// input and budget always yield byte-identical output. If even StageNamesOnly
// overflows, the text is hard-truncated by whole lines and PruneMarker is
// appended: EstimateTokens(result.Text) <= budget always holds.
//
// A non-positive budget falls back to DefaultContextBudget.
func FitBudget(cardText string, budget int) BudgetResult {
	if budget <= 0 {
		budget = DefaultContextBudget
	}
	if strings.TrimSpace(cardText) == "" {
		return BudgetResult{Text: cardText, Tokens: 0, Stage: StageFull}
	}

	for stage := StageFull; stage <= StageNamesOnly; stage++ {
		text := applyStage(cardText, stage)
		if tokens := EstimateTokens(text); tokens <= budget {
			return BudgetResult{Text: text, Tokens: tokens, Stage: stage}
		}
	}

	text := hardTruncate(applyStage(cardText, StageNamesOnly), budget)
	return BudgetResult{
		Text:      text,
		Tokens:    EstimateTokens(text),
		Stage:     StageNamesOnly,
		Truncated: true,
	}
}

// applyStage filters canonical card lines for a given rung of the ladder.
func applyStage(cardText string, stage PruneStage) string {
	if stage == StageFull {
		return cardText
	}

	lines := strings.Split(cardText, "\n")
	kept := make([]string, 0, len(lines))

	for _, line := range lines {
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
