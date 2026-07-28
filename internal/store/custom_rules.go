package store

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// SyncRulesFromMarkdowns replaces the active layer rules with the union of the
// supplied documents. Later documents override earlier duplicate layer pairs
// during auditing, which makes custom rules explicit overrides of base rules.
func (s *Store) SyncRulesFromMarkdowns(ctx context.Context, paths []string) error {
	if _, err := s.db.ExecContext(ctx, "DELETE FROM layer_rules"); err != nil {
		return fmt.Errorf("clear layer rules: %w", err)
	}
	ruleRe := regexp.MustCompile(`^\s*-\s*` + "`" + `([A-Za-z0-9_-]+)` + "`" + `\s+(cannot|can)\s+import\s+` + "`" + `([A-Za-z0-9_-]+)` + "`")
	for _, path := range paths {
		file, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("open rules markdown %s: %w", path, err)
		}
		inLayerDeps := false
		scanner := bufio.NewScanner(file)
		for scanner.Scan() {
			line := scanner.Text()
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "## ") {
				inLayerDeps = strings.Contains(strings.ToLower(trimmed), "layer dependencies")
				continue
			}
			if !inLayerDeps {
				continue
			}
			matches := ruleRe.FindStringSubmatch(line)
			if len(matches) != 4 {
				continue
			}
			allowed := matches[2] == "can"
			severity := "error"
			if allowed {
				severity = "info"
			}
			if _, err := s.db.ExecContext(ctx,
				"INSERT INTO layer_rules (src_layer, tgt_layer, allowed, severity) VALUES (?, ?, ?, ?)",
				matches[1], matches[3], boolToInt(allowed), severity); err != nil {
				file.Close()
				return fmt.Errorf("insert layer rule: %w", err)
			}
		}
		if err := scanner.Err(); err != nil {
			file.Close()
			return fmt.Errorf("read rules markdown %s: %w", path, err)
		}
		file.Close()
	}
	return nil
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// GetViolationsWithRuleFiles evaluates the same production auditors using the
// default rules plus any configured custom markdown documents.
func (s *Store) GetViolationsWithRuleFiles(ctx context.Context, customRulesPath string) ([]*dna.Violation, error) {
	if customRulesPath == "" {
		return s.GetViolations(ctx)
	}
	custom, err := ruleMarkdownFiles(customRulesPath)
	if err != nil {
		return nil, err
	}
	if len(custom) == 0 {
		return nil, fmt.Errorf("no markdown rules found at %s", customRulesPath)
	}
	if _, err := s.db.ExecContext(ctx, "DELETE FROM violations"); err != nil {
		return nil, fmt.Errorf("clear violations: %w", err)
	}
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, project := range projects {
		paths := make([]string, 0, len(custom)+1)
		defaultRules := filepath.Join(project.RootPath, "PHANES_RULES.md")
		if _, err := os.Stat(defaultRules); err == nil {
			paths = append(paths, defaultRules)
		}
		paths = append(paths, custom...)
		if err := s.SyncRulesFromMarkdowns(ctx, paths); err != nil {
			return nil, err
		}
		if err := s.AuditArchitecture(ctx, project.ID); err != nil {
			return nil, err
		}
		if err := s.AuditNamingConventions(ctx, project.ID); err != nil {
			return nil, err
		}
		if err := s.AuditNoEmojisInComments(ctx, project.ID); err != nil {
			return nil, err
		}
		if err := s.AuditCodeHealth(ctx, project.ID); err != nil {
			return nil, err
		}
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, file, severity, rule_ref, recommendation, line, from_class, to_class FROM violations ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list violations: %w", err)
	}
	defer rows.Close()
	var violations []*dna.Violation
	for rows.Next() {
		var violation dna.Violation
		var line int
		var fromClass, toClass string
		if err := rows.Scan(&violation.ID, &violation.Location, &violation.Severity, &violation.Rule, &violation.Message, &line, &fromClass, &toClass); err != nil {
			return nil, fmt.Errorf("scan violation: %w", err)
		}
		violation.Line = line
		if strings.HasPrefix(violation.Rule, "code-health") {
			violation.Function = fromClass
		}
		violations = append(violations, &violation)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(projects) > 0 {
		s.EnrichViolations(ctx, violations, projects[0].RootPath)
	}
	return violations, nil
}

func (s *Store) EnrichViolations(ctx context.Context, violations []*dna.Violation, rootPath string) {
	thresholds := loadCodeHealthThresholds(filepath.Join(rootPath, "PHANES_RULES.md"))
	for _, v := range violations {
		if !strings.HasPrefix(v.Rule, "code-health") {
			continue
		}

		fullPath := filepath.Join(rootPath, v.Location)
		s.enrichSingleViolation(ctx, v, fullPath, thresholds)
	}
}

func (s *Store) enrichSingleViolation(ctx context.Context, v *dna.Violation, fullPath string, thresholds codeHealthThresholds) {
	switch v.Rule {
	case "code-health-long-function":
		s.enrichLongFunction(v, fullPath, thresholds.MaxFunctionLines)
	case "code-health-deep-nesting":
		s.enrichDeepNesting(v, fullPath, thresholds.MaxNestingDepth)
	case "code-health-too-many-params":
		s.enrichTooManyParams(v, fullPath, thresholds.MaxParamsPerFunction)
	case "code-health-god-object":
		s.enrichGodObject(ctx, v, thresholds.MaxFunctionsPerFile)
	}
}

func (s *Store) enrichLongFunction(v *dna.Violation, fullPath string, limit int) {
	v.Limit = limit
	v.SuggestedFix = "extract_method"
	start, end, candidates, err := getFunctionLineRangeAndCandidates(fullPath, v.Line)
	if err == nil {
		v.Lines = []int{start, end}
		v.Actual = end - start + 1
		v.ExtractCandidates = candidates
	}
}

func (s *Store) enrichDeepNesting(v *dna.Violation, fullPath string, limit int) {
	v.Limit = limit
	v.SuggestedFix = "extract_method"
	start, end, _, err := getFunctionLineRangeAndCandidates(fullPath, v.Line)
	if err == nil {
		v.Lines = []int{start, end}
		depth, _, errDepth := computeNestingAndParams(fullPath, v.Line)
		if errDepth == nil {
			v.Actual = depth
		}
	}
}

func (s *Store) enrichTooManyParams(v *dna.Violation, fullPath string, limit int) {
	v.Limit = limit
	v.SuggestedFix = "introduce_parameter_object"
	start, end, _, err := getFunctionLineRangeAndCandidates(fullPath, v.Line)
	if err == nil {
		v.Lines = []int{start, end}
		_, params, errParams := computeNestingAndParams(fullPath, v.Line)
		if errParams == nil {
			v.Actual = params
		}
	}
}

func (s *Store) enrichGodObject(ctx context.Context, v *dna.Violation, limit int) {
	v.Limit = limit
	v.SuggestedFix = "split_file"
	var fileID int64
	err := s.db.QueryRowContext(ctx, "SELECT id FROM source_files WHERE rel_path = ?", v.Location).Scan(&fileID)
	if err == nil {
		var count int
		errCount := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM ast_nodes WHERE file_id = ? AND node_type IN ('function','method')", fileID).Scan(&count)
		if errCount == nil {
			v.Actual = count
		}
	}
}

type blockStartInfo struct {
	startLine int
	comment   string
}

type braceState struct {
	curDepth   int
	started    bool
	blockStack []blockStartInfo
	candidates []dna.ExtractCandidate
}

func getFunctionLineRangeAndCandidates(filePath string, startLine int) (start int, end int, candidates []dna.ExtractCandidate, err error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return 0, 0, nil, err
	}
	lines := strings.Split(string(data), "\n")
	if startLine < 1 || startLine > len(lines) {
		return 0, 0, nil, fmt.Errorf("start line out of bounds")
	}

	declEndLineIdx, errDecl := findDeclEndLineIdx(lines, startLine)
	if errDecl != nil {
		return 0, 0, nil, errDecl
	}

	endLine, candidates := scanBracesAndExtract(lines, declEndLineIdx)
	return startLine, endLine, candidates, nil
}

func findDeclEndLineIdx(lines []string, startLine int) (int, error) {
	for i := startLine - 1; i < len(lines); i++ {
		if strings.Contains(lines[i], string(rune(123))) {
			return i, nil
		}
	}
	return startLine - 1, nil
}

func scanBracesAndExtract(lines []string, declEndLineIdx int) (int, []dna.ExtractCandidate) {
	state := &braceState{
		curDepth:   0,
		started:    false,
		blockStack: nil,
		candidates: nil,
	}
	endLine := declEndLineIdx + 1

	for i := declEndLineIdx; i < len(lines); i++ {
		endLine, done := processLineBraces(lines, i, state)
		if done {
			return endLine, state.candidates
		}
	}
	return endLine, state.candidates
}

func processLineBraces(lines []string, i int, state *braceState) (int, bool) {
	for _, ch := range lines[i] {
		handleCharBrace(lines, i, ch, state)
	}
	if state.started && state.curDepth <= 0 {
		return i + 1, true
	}
	return i + 1, false
}

func handleCharBrace(lines []string, lineIdx int, ch rune, state *braceState) {
	if ch == rune(123) {
		state.curDepth++
		state.started = true
		if state.curDepth == 2 {
			state.blockStack = append(state.blockStack, newBlockStartInfo(lineIdx+1, findCommentAbove(lines, lineIdx)))
		}
	} else if ch == rune(125) {
		if state.curDepth == 2 && len(state.blockStack) > 0 {
			startInfo := state.blockStack[len(state.blockStack)-1]
			state.blockStack = state.blockStack[:len(state.blockStack)-1]
			if (lineIdx+1)-startInfo.startLine+1 >= 5 {
				name := getCandidateName(startInfo.comment, startInfo.startLine)
				state.candidates = append(state.candidates, newExtractCandidate(name, startInfo.startLine, lineIdx+1))
			}
		}
		state.curDepth--
	}
}
