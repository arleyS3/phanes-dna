package store

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// codeHealthThresholds holds the configurable limits used by AuditCodeHealth
// to flag spaghetti-code smells (long functions, God Objects, deep nesting,
// and excessive parameter counts). Values default to sane baselines when
// PHANES_RULES.md is missing or lacks a "Code Health Thresholds" section.
type codeHealthThresholds struct {
	MaxFunctionLines     int
	MaxFunctionsPerFile  int
	MaxNestingDepth      int
	MaxParamsPerFunction int
}

// defaultCodeHealthThresholds returns the built-in fallback limits.
func defaultCodeHealthThresholds() codeHealthThresholds {
	return codeHealthThresholds{
		MaxFunctionLines:     50,
		MaxFunctionsPerFile:  20,
		MaxNestingDepth:      4,
		MaxParamsPerFunction: 5,
	}
}

// loadCodeHealthThresholds reads the "## 4. Code Health Thresholds" section
// from the PHANES_RULES.md located at rulesFilePath and returns the
// configured thresholds, falling back to defaults for any missing key,
// missing section, or unreadable file.
func loadCodeHealthThresholds(rulesFilePath string) codeHealthThresholds {
	thresholds := defaultCodeHealthThresholds()

	file, err := os.Open(rulesFilePath)
	if err != nil {
		return thresholds
	}
	defer file.Close()

	inSection := false
	kvRegex := regexp.MustCompile(`(?i)-\s*([a-zA-Z0-9_\-]+):\s*` + "`" + `([^` + "`" + `]+)` + "`")

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if strings.HasPrefix(line, "##") {
			inSection = strings.Contains(strings.ToLower(line), "code health thresholds")
			continue
		}

		if !inSection {
			continue
		}

		match := kvRegex.FindStringSubmatch(line)
		if len(match) < 3 {
			continue
		}

		key := strings.ToLower(strings.TrimSpace(match[1]))
		value, errConv := strconv.Atoi(strings.TrimSpace(match[2]))
		if errConv != nil {
			continue
		}

		switch key {
		case "max_function_lines":
			thresholds.MaxFunctionLines = value
		case "max_functions_per_file":
			thresholds.MaxFunctionsPerFile = value
		case "max_nesting_depth":
			thresholds.MaxNestingDepth = value
		case "max_params_per_function":
			thresholds.MaxParamsPerFunction = value
		}
	}

	return thresholds
}

// GetFileLayers returns the layer assigned to each of the given rel_paths
// for projectID, as indexed in source_files. Paths not found in the index
// are omitted from the result map. Used by the commit-message scope-vs-layer
// cross-check (see githooks.ScopeLayerContext).
func (s *Store) GetFileLayers(ctx context.Context, projectID int64, paths []string) (map[string]string, error) {
	result := make(map[string]string)
	if len(paths) == 0 {
		return result, nil
	}

	placeholders := make([]string, len(paths))
	args := make([]interface{}, 0, len(paths)+1)
	args = append(args, projectID)
	for i, p := range paths {
		placeholders[i] = "?"
		args = append(args, p)
	}

	query := fmt.Sprintf(
		"SELECT rel_path, layer FROM source_files WHERE project_id = ? AND rel_path IN (%s)",
		strings.Join(placeholders, ","))

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list file layers: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var relPath, layer string
		if err := rows.Scan(&relPath, &layer); err != nil {
			return nil, fmt.Errorf("scan file layer: %w", err)
		}
		result[relPath] = layer
	}

	return result, rows.Err()
}

// healthFuncNode is a lightweight projection of an ast_nodes row used by
// AuditCodeHealth's smell detectors.
type healthFuncNode struct {
	id        int64
	name      string
	startLine int
}

// AuditCodeHealth scans indexed source files for spaghetti-code smells:
// long functions, God Objects (too many functions per file), excessive
// nesting depth, and functions with too many parameters. Detected smells
// are persisted as dna.Violation rows in the existing violations table,
// following the same pattern as AuditArchitecture/AuditNamingConventions.
func (s *Store) AuditCodeHealth(ctx context.Context, projectID int64) error {
	var rootPath string
	if err := s.db.QueryRowContext(ctx, "SELECT root_path FROM projects WHERE id = ?", projectID).Scan(&rootPath); err != nil {
		return fmt.Errorf("get project root: %w", err)
	}

	thresholds := loadCodeHealthThresholds(filepath.Join(rootPath, "PHANES_RULES.md"))

	rowsFiles, err := s.db.QueryContext(ctx, "SELECT id, rel_path FROM source_files WHERE project_id = ?", projectID)
	if err != nil {
		return fmt.Errorf("list source files: %w", err)
	}
	defer rowsFiles.Close()

	type sourceFileInfo struct {
		id      int64
		relPath string
	}
	var files []sourceFileInfo
	for rowsFiles.Next() {
		var f sourceFileInfo
		if err := rowsFiles.Scan(&f.id, &f.relPath); err != nil {
			return fmt.Errorf("scan source file: %w", err)
		}
		files = append(files, f)
	}

	for _, f := range files {
		rowsNodes, err := s.db.QueryContext(ctx,
			`SELECT id, name, start_line FROM ast_nodes WHERE file_id = ? AND node_type IN ('function','method') ORDER BY start_line`, f.id)
		if err != nil {
			return fmt.Errorf("list ast_nodes for %s: %w", f.relPath, err)
		}

		var nodes []healthFuncNode
		for rowsNodes.Next() {
			var n healthFuncNode
			if err := rowsNodes.Scan(&n.id, &n.name, &n.startLine); err != nil {
				rowsNodes.Close()
				return fmt.Errorf("scan ast_node for %s: %w", f.relPath, err)
			}
			nodes = append(nodes, n)
		}
		rowsNodes.Close()

		if err := s.auditLongFunctions(ctx, rootPath, f.relPath, nodes, thresholds); err != nil {
			return err
		}

		if err := s.auditGodObject(ctx, f.relPath, nodes, thresholds); err != nil {
			return err
		}

		s.auditNestingAndParams(ctx, rootPath, f.relPath, nodes, thresholds)
	}

	return nil
}

// fileLineCount returns the number of lines in the source file located at
// rootPath/relPath, or 0 if the file cannot be read.
func fileLineCount(rootPath, relPath string) int {
	full := filepath.Join(rootPath, relPath)
	file, err := os.Open(full)
	if err != nil {
		return 0
	}
	defer file.Close()

	lines := 0
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		lines++
	}
	return lines
}

// auditLongFunctions flags any function/method whose line span exceeds
// MaxFunctionLines. Span is approximated as the delta to the next sibling
// function's start_line, or to the file's total line count for the last
// function in the file.
func (s *Store) auditLongFunctions(ctx context.Context, rootPath, relPath string, nodes []healthFuncNode, thresholds codeHealthThresholds) error {
	if len(nodes) == 0 {
		return nil
	}

	fileEnd := fileLineCount(rootPath, relPath)

	for i, n := range nodes {
		var span int
		if i+1 < len(nodes) {
			span = nodes[i+1].startLine - n.startLine
		} else {
			span = fileEnd - n.startLine
		}
		if span < 0 {
			span = 0
		}

		if span > thresholds.MaxFunctionLines {
			recommendation := fmt.Sprintf(
				"La función '%s' tiene %d líneas, superando el máximo permitido de %d.",
				n.name, span, thresholds.MaxFunctionLines)

			_, _ = s.db.ExecContext(ctx,
				`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
				 VALUES(?, ?, ?, ?, ?, ?, ?)`,
				relPath, n.startLine, n.name, "", "warning", "code-health-long-function", recommendation)
		}
	}

	return nil
}

// auditGodObject flags files whose function/method count exceeds
// MaxFunctionsPerFile.
func (s *Store) auditGodObject(ctx context.Context, relPath string, nodes []healthFuncNode, thresholds codeHealthThresholds) error {
	count := len(nodes)
	if count <= thresholds.MaxFunctionsPerFile {
		return nil
	}

	recommendation := fmt.Sprintf(
		"El archivo '%s' define %d funciones/métodos, superando el máximo permitido de %d. Considerá dividirlo en archivos más pequeños.",
		relPath, count, thresholds.MaxFunctionsPerFile)

	_, _ = s.db.ExecContext(ctx,
		`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
		 VALUES(?, ?, ?, ?, ?, ?, ?)`,
		relPath, 1, "", "", "warning", "code-health-god-object", recommendation)

	return nil
}

// auditNestingAndParams flags functions/methods whose block-nesting depth
// exceeds MaxNestingDepth or whose parameter count exceeds
// MaxParamsPerFunction. Per spec, nesting/param data is derived by
// re-reading the source file on disk; if that file is unreadable, the
// node is skipped silently (no error surfaced, no violation inserted).
func (s *Store) auditNestingAndParams(ctx context.Context, rootPath, relPath string, nodes []healthFuncNode, thresholds codeHealthThresholds) {
	if len(nodes) == 0 {
		return
	}

	full := filepath.Join(rootPath, relPath)

	for _, n := range nodes {
		depth, params, err := computeNestingAndParams(full, n.startLine)
		if err != nil {
			// Nesting/param data unavailable for this node: skip without erroring.
			continue
		}

		if depth > thresholds.MaxNestingDepth {
			recommendation := fmt.Sprintf(
				"La función '%s' tiene una profundidad de anidamiento de %d, superando el máximo permitido de %d.",
				n.name, depth, thresholds.MaxNestingDepth)

			_, _ = s.db.ExecContext(ctx,
				`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
				 VALUES(?, ?, ?, ?, ?, ?, ?)`,
				relPath, n.startLine, n.name, "", "warning", "code-health-deep-nesting", recommendation)
		}

		if params > thresholds.MaxParamsPerFunction {
			recommendation := fmt.Sprintf(
				"La función '%s' tiene %d parámetros, superando el máximo permitido de %d.",
				n.name, params, thresholds.MaxParamsPerFunction)

			_, _ = s.db.ExecContext(ctx,
				`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
				 VALUES(?, ?, ?, ?, ?, ?, ?)`,
				relPath, n.startLine, n.name, "", "warning", "code-health-too-many-params", recommendation)
		}
	}
}

// computeNestingAndParams reads the source file at filePath and, starting
// at startLine (1-indexed, the function/method declaration line), computes:
//   - depth: the maximum brace-nesting depth reached inside the function
//     body (the function's own opening brace counts as depth 1)
//   - params: the number of top-level, comma-separated parameters declared
//     in the first "(...)" group after the function name, excluding a Go
//     method receiver "(r *T)" when present
//
// It returns an error only if the file cannot be opened/read; callers
// should skip nesting/param evaluation for that node without treating the
// error as fatal (see spec: "Nesting data unavailable").
func computeNestingAndParams(filePath string, startLine int) (depth int, params int, err error) {
	data, readErr := os.ReadFile(filePath)
	if readErr != nil {
		return 0, 0, fmt.Errorf("read file %s: %w", filePath, readErr)
	}

	lines := strings.Split(string(data), "\n")
	if startLine < 1 || startLine > len(lines) {
		return 0, 0, fmt.Errorf("start line %d out of range for %s", startLine, filePath)
	}

	// Reconstruct the declaration signature: it may span multiple lines
	// before the opening "{". Concatenate lines from startLine until we
	// see the first "{".
	var sig strings.Builder
	declEndLineIdx := startLine - 1
	for i := startLine - 1; i < len(lines); i++ {
		sig.WriteString(lines[i])
		sig.WriteString("\n")
		declEndLineIdx = i
		if strings.Contains(lines[i], "{") {
			break
		}
	}

	params = countTopLevelParams(sig.String())

	// Walk braces starting from the declaration's opening "{" to compute
	// max nesting depth, stopping when we return to depth 0.
	maxDepth := 0
	curDepth := 0
	started := false
	for i := declEndLineIdx; i < len(lines); i++ {
		for _, ch := range lines[i] {
			switch ch {
			case '{':
				curDepth++
				started = true
				if curDepth > maxDepth {
					maxDepth = curDepth
				}
			case '}':
				curDepth--
			}
		}
		if started && curDepth <= 0 {
			break
		}
	}

	return maxDepth, params, nil
}

// countTopLevelParams extracts the first "(...)" group in sig (the
// function's parameter list) and counts top-level comma-separated
// parameters, ignoring a Go method receiver group "(r *T)" that precedes
// the parameter list, and ignoring commas nested inside further
// parens/brackets (e.g. func literals or generics as param types).
func countTopLevelParams(sig string) int {
	// Strip a leading Go method receiver: "func (r *T) Name(...)"
	trimmed := strings.TrimSpace(sig)
	if strings.HasPrefix(trimmed, "func (") {
		if closeIdx := matchingParenIndex(trimmed, strings.Index(trimmed, "(")); closeIdx != -1 {
			trimmed = trimmed[closeIdx+1:]
		}
	}

	openIdx := strings.Index(trimmed, "(")
	if openIdx == -1 {
		return 0
	}
	closeIdx := matchingParenIndex(trimmed, openIdx)
	if closeIdx == -1 || closeIdx <= openIdx+1 {
		return 0
	}

	paramList := trimmed[openIdx+1 : closeIdx]
	if strings.TrimSpace(paramList) == "" {
		return 0
	}

	depth := 0
	count := 1
	for _, ch := range paramList {
		switch ch {
		case '(', '[', '{':
			depth++
		case ')', ']', '}':
			depth--
		case ',':
			if depth == 0 {
				count++
			}
		}
	}
	return count
}

// matchingParenIndex returns the index of the ')' matching the '(' at
// openIdx, or -1 if unbalanced within s.
func matchingParenIndex(s string, openIdx int) int {
	if openIdx < 0 || openIdx >= len(s) || s[openIdx] != '(' {
		return -1
	}
	depth := 0
	for i := openIdx; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}
