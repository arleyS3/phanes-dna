package dna

import (
	"strings"
	"unicode"
)

// CompressionMode controls how aggressively Caveman filters.
type CompressionMode int

const (
	// Lenient applies courtesies and hedging only.
	Lenient CompressionMode = iota
	// Normal also removes discourse connectors.
	Normal
	// Aggressive also removes language-specific articles.
	Aggressive
)

func (m CompressionMode) String() string {
	switch m {
	case Lenient:
		return "lenient"
	case Normal:
		return "normal"
	case Aggressive:
		return "aggressive"
	default:
		return "unknown"
	}
}

// CompressionOptions selects the prose lexicon and words that must never be
// removed. TechnicalTerms are compared case-insensitively.
type CompressionOptions struct {
	Language       string
	TechnicalTerms []string
}

// CompressResult holds the outcome of a Caveman compression pass.
type CompressResult struct {
	OriginalSize   int
	CompressedSize int
	Ratio          float64
	Mode           CompressionMode
	Text           string
}

type lexicalRule struct {
	words []string
	stage CompressionMode
}

// Compress preserves the original API and English behavior. New callers that
// need language-specific filtering or a technical whitelist use
// CompressWithOptions.
func Compress(text string, mode CompressionMode) CompressResult {
	return CompressWithOptions(text, mode, CompressionOptions{Language: "en"})
}

// CompressWithOptions removes complete lexical phrases rather than applying
// regex substitutions. That prevents partial identifier matches and allows
// language-specific lexicons without changing source code or technical terms.
func CompressWithOptions(text string, mode CompressionMode, options CompressionOptions) CompressResult {
	originalSize := len([]byte(text))
	technical := make(map[string]struct{}, len(options.TechnicalTerms))
	for _, term := range options.TechnicalTerms {
		if normalized := normalizeWord(term); normalized != "" {
			technical[normalized] = struct{}{}
		}
	}

	tokens := tokenize(text)
	intervals := make([]textInterval, 0)
	for _, rule := range rulesForLanguage(options.Language) {
		if rule.stage > mode {
			continue
		}
		for start := 0; start+len(rule.words) <= len(tokens); start++ {
			if !matchesRule(text, tokens, start, rule.words) || includesTechnicalTerm(tokens, start, len(rule.words), technical) {
				continue
			}
			intervals = append(intervals, textInterval{start: tokens[start].start, end: tokens[start+len(rule.words)-1].end})
		}
	}

	out := normalizeWhitespace(removeIntervals(text, intervals))
	compressedSize := len([]byte(out))
	ratio := 0.0
	if originalSize > 0 {
		ratio = 1 - float64(compressedSize)/float64(originalSize)
	}
	return CompressResult{OriginalSize: originalSize, CompressedSize: compressedSize, Ratio: ratio, Mode: mode, Text: out}
}

type lexicalToken struct {
	text       string
	normalized string
	start      int
	end        int
}

type textInterval struct{ start, end int }

func tokenize(text string) []lexicalToken {
	var tokens []lexicalToken
	start := -1
	for index, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '\'' || r == '’' {
			if start < 0 {
				start = index
			}
			continue
		}
		if start >= 0 {
			tokens = append(tokens, newToken(text, start, index))
			start = -1
		}
	}
	if start >= 0 {
		tokens = append(tokens, newToken(text, start, len(text)))
	}
	return tokens
}

func newToken(text string, start, end int) lexicalToken {
	value := text[start:end]
	return lexicalToken{text: value, normalized: normalizeWord(value), start: start, end: end}
}

func normalizeWord(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func matchesRule(text string, tokens []lexicalToken, start int, words []string) bool {
	for offset, word := range words {
		if tokens[start+offset].normalized != word {
			return false
		}
		if offset > 0 && !whitespaceOnly(text[tokens[start+offset-1].end:tokens[start+offset].start]) {
			return false
		}
	}
	return true
}

func whitespaceOnly(text string) bool {
	for _, r := range text {
		if !unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func includesTechnicalTerm(tokens []lexicalToken, start, length int, technical map[string]struct{}) bool {
	for _, token := range tokens[start : start+length] {
		if _, protected := technical[token.normalized]; protected {
			return true
		}
	}
	return false
}

func removeIntervals(text string, intervals []textInterval) string {
	if len(intervals) == 0 {
		return text
	}
	// Rules may overlap; merge their byte ranges before rebuilding the text.
	for i := 0; i < len(intervals); i++ {
		for j := i + 1; j < len(intervals); j++ {
			if intervals[j].start < intervals[i].start {
				intervals[i], intervals[j] = intervals[j], intervals[i]
			}
		}
	}
	merged := intervals[:0]
	for _, interval := range intervals {
		if len(merged) == 0 || interval.start > merged[len(merged)-1].end {
			merged = append(merged, interval)
			continue
		}
		if interval.end > merged[len(merged)-1].end {
			merged[len(merged)-1].end = interval.end
		}
	}
	var out strings.Builder
	position := 0
	for _, interval := range merged {
		out.WriteString(text[position:interval.start])
		position = interval.end
	}
	out.WriteString(text[position:])
	return out.String()
}

func normalizeWhitespace(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

func rulesForLanguage(language string) []lexicalRule {
	switch strings.ToLower(language) {
	case "es":
		return []lexicalRule{
			{[]string{"por", "favor"}, Lenient}, {[]string{"gracias"}, Lenient}, {[]string{"quisiera"}, Lenient},
			{[]string{"tal", "vez"}, Lenient}, {[]string{"quizás"}, Lenient}, {[]string{"quizas"}, Lenient}, {[]string{"creo", "que"}, Lenient}, {[]string{"posiblemente"}, Lenient},
			{[]string{"sin", "embargo"}, Normal}, {[]string{"además"}, Normal}, {[]string{"ademas"}, Normal}, {[]string{"por", "lo", "tanto"}, Normal},
			{[]string{"el"}, Aggressive}, {[]string{"la"}, Aggressive}, {[]string{"los"}, Aggressive}, {[]string{"las"}, Aggressive}, {[]string{"un"}, Aggressive}, {[]string{"una"}, Aggressive},
		}
	case "de":
		return []lexicalRule{
			{[]string{"bitte"}, Lenient}, {[]string{"danke"}, Lenient}, {[]string{"ich", "möchte"}, Lenient},
			{[]string{"vielleicht"}, Lenient}, {[]string{"ich", "denke"}, Lenient}, {[]string{"möglicherweise"}, Lenient},
			{[]string{"jedoch"}, Normal}, {[]string{"außerdem"}, Normal}, {[]string{"daher"}, Normal},
			{[]string{"der"}, Aggressive}, {[]string{"die"}, Aggressive}, {[]string{"das"}, Aggressive}, {[]string{"ein"}, Aggressive}, {[]string{"eine"}, Aggressive},
		}
	default:
		return []lexicalRule{
			{[]string{"please"}, Lenient}, {[]string{"kindly"}, Lenient}, {[]string{"thank", "you"}, Lenient}, {[]string{"i'd", "like", "to"}, Lenient}, {[]string{"i’d", "like", "to"}, Lenient},
			{[]string{"maybe"}, Lenient}, {[]string{"perhaps"}, Lenient}, {[]string{"i", "think"}, Lenient}, {[]string{"might", "be"}, Lenient}, {[]string{"possibly"}, Lenient}, {[]string{"presumably"}, Lenient}, {[]string{"arguably"}, Lenient}, {[]string{"typically"}, Lenient}, {[]string{"supposedly"}, Lenient},
			{[]string{"however"}, Normal}, {[]string{"furthermore"}, Normal}, {[]string{"moreover"}, Normal}, {[]string{"additionally"}, Normal}, {[]string{"nevertheless"}, Normal}, {[]string{"nonetheless"}, Normal}, {[]string{"consequently"}, Normal}, {[]string{"thereby"}, Normal}, {[]string{"henceforth"}, Normal},
			{[]string{"a"}, Aggressive}, {[]string{"an"}, Aggressive}, {[]string{"the"}, Aggressive},
		}
	}
}
