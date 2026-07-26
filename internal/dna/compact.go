package dna

import (
	"fmt"
	"sort"
	"strings"
)

// FormatCompactGraph groups edges by (Symbol, FilePath, Level) and produces
// one line per group listing the dep_types.
//
//   Symbol (file) → depType1, depType2
//   L1 Symbol (file) → depType1
//
// Groups share a line only when all fields (Symbol, FilePath, Level) match.
// Edges are sorted by Symbol for deterministic output.
func FormatCompactGraph(edges []GraphCompactEdge) string {
	if len(edges) == 0 {
		return ""
	}

	type groupKey struct {
		symbol   string
		filePath string
		level    int
	}

	groups := make(map[groupKey]map[string]bool)
	order := make([]groupKey, 0, len(edges))

	for _, e := range edges {
		key := groupKey{symbol: e.Symbol, filePath: e.FilePath, level: e.Level}
		if _, ok := groups[key]; !ok {
			order = append(order, key)
			groups[key] = make(map[string]bool)
		}
		groups[key][e.DepType] = true
	}

	sort.Slice(order, func(i, j int) bool {
		if order[i].level != order[j].level {
			return order[i].level < order[j].level
		}
		return order[i].symbol < order[j].symbol
	})

	var lines []string
	for _, key := range order {
		deps := make([]string, 0, len(groups[key]))
		for d := range groups[key] {
			deps = append(deps, d)
		}
		sort.Strings(deps)

		prefix := ""
		if key.level > 0 {
			prefix = fmt.Sprintf("L%d ", key.level)
		}
		lines = append(lines, fmt.Sprintf("%s%s (%s) → %s",
			prefix, key.symbol, key.filePath, strings.Join(deps, ", ")))
	}

	return strings.Join(lines, "\n")
}

// TruncateByTokens performs line-wise hard truncation, keeping the largest
// whole-line prefix that fits within the given token budget, then appending
// PruneMarker ("…"). Returns the original text when it already fits.
func TruncateByTokens(text string, budget int) string {
	if text == "" || budget <= 0 {
		return ""
	}
	if EstimateTokens(text) <= budget {
		return text
	}

	lines := strings.Split(text, "\n")

	best := PruneMarker
	lo, hi := 0, len(lines)

	for lo <= hi {
		mid := (lo + hi) / 2
		candidate := strings.Join(lines[:mid], "\n")
		if candidate != "" {
			candidate += "\n" + PruneMarker
		} else {
			candidate = PruneMarker
		}

		if EstimateTokens(candidate) <= budget {
			best = candidate
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}

	return best
}
