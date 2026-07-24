package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// --- Task 1.1 / 4.5: loadCodeHealthThresholds ---

func TestLoadCodeHealthThresholds(t *testing.T) {
	tests := []struct {
		name     string
		markdown string // "" means: do not create the file at all
		want     codeHealthThresholds
	}{
		{
			name:     "missing file falls back to defaults",
			markdown: "",
			want: codeHealthThresholds{
				MaxFunctionLines:     50,
				MaxFunctionsPerFile:  20,
				MaxNestingDepth:      4,
				MaxParamsPerFunction: 5,
			},
		},
		{
			name: "missing section 4 falls back to defaults",
			markdown: "# Rules\n\n## 1. Layer Dependencies\n" +
				"## 2. Code Conventions (LLM Evaluated)\n- some rule\n",
			want: codeHealthThresholds{
				MaxFunctionLines:     50,
				MaxFunctionsPerFile:  20,
				MaxNestingDepth:      4,
				MaxParamsPerFunction: 5,
			},
		},
		{
			name: "custom thresholds honored",
			markdown: "# Rules\n\n## 4. Code Health Thresholds\n" +
				"- max_function_lines: `100`\n" +
				"- max_functions_per_file: `30`\n" +
				"- max_nesting_depth: `6`\n" +
				"- max_params_per_function: `8`\n",
			want: codeHealthThresholds{
				MaxFunctionLines:     100,
				MaxFunctionsPerFile:  30,
				MaxNestingDepth:      6,
				MaxParamsPerFunction: 8,
			},
		},
		{
			name: "partial section 4 keeps defaults for missing keys",
			markdown: "## 4. Code Health Thresholds\n" +
				"- max_function_lines: `75`\n",
			want: codeHealthThresholds{
				MaxFunctionLines:     75,
				MaxFunctionsPerFile:  20,
				MaxNestingDepth:      4,
				MaxParamsPerFunction: 5,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "PHANES_RULES.md")

			if tc.markdown != "" {
				if err := os.WriteFile(path, []byte(tc.markdown), 0o644); err != nil {
					t.Fatalf("write rules markdown: %v", err)
				}
			}

			got := loadCodeHealthThresholds(path)
			if got != tc.want {
				t.Errorf("loadCodeHealthThresholds() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// --- test helpers shared by Phase 2/4 detector tests ---

func newHealthTestStore(t *testing.T) (*Store, int64, string) {
	t.Helper()

	s, err := NewStore(":memory:")
	if err != nil {
		t.Fatalf("NewStore: %v", err)
	}
	t.Cleanup(func() { s.Close() })

	rootPath := t.TempDir()
	ctx := context.Background()
	projID, err := s.InsertProject(ctx, &dna.Project{
		Name:       "health-test",
		RootPath:   rootPath,
		DetectedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("InsertProject: %v", err)
	}
	return s, projID, rootPath
}

func insertHealthSourceFile(t *testing.T, s *Store, projID int64, relPath, layer string) int64 {
	t.Helper()
	ctx := context.Background()
	fileID, err := s.InsertSourceFile(ctx, projID, &dna.SourceFile{
		Path:   relPath,
		Layers: []string{layer},
	})
	if err != nil {
		t.Fatalf("InsertSourceFile(%s): %v", relPath, err)
	}
	return fileID
}

func insertHealthASTNode(t *testing.T, s *Store, fileID int64, nodeType, name string, startLine int) int64 {
	t.Helper()
	ctx := context.Background()
	id, err := s.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: nodeType, Name: name, Line: startLine})
	if err != nil {
		t.Fatalf("InsertASTNode(%s): %v", name, err)
	}
	return id
}

func writeHealthSourceFile(t *testing.T, rootPath, relPath string, lines int) {
	t.Helper()
	full := filepath.Join(rootPath, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	var b strings.Builder
	for i := 0; i < lines; i++ {
		b.WriteString("// line\n")
	}
	if err := os.WriteFile(full, []byte(b.String()), 0o644); err != nil {
		t.Fatalf("write source file: %v", err)
	}
}

func getViolationsRaw(t *testing.T, s *Store) []*dna.Violation {
	t.Helper()
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, `SELECT file, severity, rule_ref, recommendation FROM violations ORDER BY id`)
	if err != nil {
		t.Fatalf("query violations: %v", err)
	}
	defer rows.Close()

	var out []*dna.Violation
	for rows.Next() {
		var v dna.Violation
		if err := rows.Scan(&v.Location, &v.Severity, &v.Rule, &v.Message); err != nil {
			t.Fatalf("scan violation: %v", err)
		}
		out = append(out, &v)
	}
	return out
}

// --- Task 2.1/2.2: long-function detection ---

func TestAuditCodeHealth_LongFunction(t *testing.T) {
	type node struct {
		name      string
		startLine int
	}
	tests := []struct {
		name        string
		fileLines   int
		nodes       []node
		wantFlagged map[string]bool // function name -> expect a long-function violation
	}{
		{
			name:      "function exceeds threshold",
			fileLines: 120,
			nodes: []node{
				{"shortFn", 1},
				{"longFn", 10}, // spans to file end: 120-10=110 lines > 50
			},
			wantFlagged: map[string]bool{"shortFn": false, "longFn": true},
		},
		{
			name:      "function within threshold",
			fileLines: 40,
			nodes: []node{
				{"tinyFn", 1}, // spans to file end: 40-1=39 lines <= 50
			},
			wantFlagged: map[string]bool{"tinyFn": false},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, projID, rootPath := newHealthTestStore(t)
			relPath := "pkg/sample.go"
			writeHealthSourceFile(t, rootPath, relPath, tc.fileLines)
			fileID := insertHealthSourceFile(t, s, projID, relPath, "domain")

			for _, n := range tc.nodes {
				insertHealthASTNode(t, s, fileID, "function", n.name, n.startLine)
			}

			ctx := context.Background()
			if err := s.AuditCodeHealth(ctx, projID); err != nil {
				t.Fatalf("AuditCodeHealth: %v", err)
			}

			violations := getViolationsRaw(t, s)
			for fnName, wantFlag := range tc.wantFlagged {
				flagged := false
				for _, v := range violations {
					if v.Rule == "code-health-long-function" && strings.Contains(v.Message, fnName) {
						flagged = true
					}
				}
				if flagged != wantFlag {
					t.Errorf("function %q: flagged=%v, want %v (violations=%+v)", fnName, flagged, wantFlag, violations)
				}
			}
		})
	}
}

// --- Task 2.3 / 4.2: God Object detection ---

func TestAuditCodeHealth_GodObject(t *testing.T) {
	tests := []struct {
		name          string
		functionCount int
		wantFlagged   bool
	}{
		{name: "file exceeds function count", functionCount: 35, wantFlagged: true},
		{name: "file within function count", functionCount: 10, wantFlagged: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s, projID, rootPath := newHealthTestStore(t)
			relPath := "pkg/big.go"
			writeHealthSourceFile(t, rootPath, relPath, 2000)
			fileID := insertHealthSourceFile(t, s, projID, relPath, "store")

			for i := 0; i < tc.functionCount; i++ {
				insertHealthASTNode(t, s, fileID, "method", fmt.Sprintf("Method%d", i), 10+i*20)
			}

			ctx := context.Background()
			if err := s.AuditCodeHealth(ctx, projID); err != nil {
				t.Fatalf("AuditCodeHealth: %v", err)
			}

			violations := getViolationsRaw(t, s)
			flagged := false
			for _, v := range violations {
				if v.Rule == "code-health-god-object" && v.Location == relPath {
					flagged = true
				}
			}
			if flagged != tc.wantFlagged {
				t.Errorf("god-object flagged=%v, want %v (violations=%+v)", flagged, tc.wantFlagged, violations)
			}
		})
	}
}

// TestAuditCodeHealth_SqliteGoRegression is the proposal's proof requirement:
// running AuditCodeHealth against the real internal/store/sqlite.go source
// (indexed with its actual Store method count) must flag it as a God Object
// under default thresholds (max_functions_per_file=20). The proposal cited
// 35 methods at write time; this test asserts against the file's real,
// current method count so the regression check never silently rots.
func TestAuditCodeHealth_SqliteGoRegression(t *testing.T) {
	s, projID, rootPath := newHealthTestStore(t)

	// Copy the real sqlite.go into the test project root so fileLineCount
	// reads real content, then index it with the real method count (35).
	src, err := os.ReadFile("sqlite.go")
	if err != nil {
		t.Fatalf("read real sqlite.go: %v", err)
	}
	relPath := "internal/store/sqlite.go"
	full := filepath.Join(rootPath, relPath)
	if mkErr := os.MkdirAll(filepath.Dir(full), 0o755); mkErr != nil {
		t.Fatalf("mkdir: %v", mkErr)
	}
	if err := os.WriteFile(full, src, 0o644); err != nil {
		t.Fatalf("write sqlite.go copy: %v", err)
	}

	fileID := insertHealthSourceFile(t, s, projID, relPath, "store")

	methodRe := regexp.MustCompile(`(?m)^func \(s \*Store\) (\w+)\(`)
	lines := strings.Split(string(src), "\n")
	methodCount := 0
	for lineNum, line := range lines {
		if m := methodRe.FindStringSubmatch(line); m != nil {
			insertHealthASTNode(t, s, fileID, "method", m[1], lineNum+1)
			methodCount++
		}
	}
	if methodCount <= 20 {
		t.Fatalf("expected sqlite.go's real Store method count (%d) to exceed the default max_functions_per_file threshold (20) for this regression check to be meaningful", methodCount)
	}

	ctx := context.Background()
	if err := s.AuditCodeHealth(ctx, projID); err != nil {
		t.Fatalf("AuditCodeHealth: %v", err)
	}

	violations := getViolationsRaw(t, s)
	v := findViolationWithRule(violations, "code-health-god-object")
	if v == nil {
		t.Fatalf("expected internal/store/sqlite.go to be flagged as code-health-god-object with %d methods, got violations=%+v", methodCount, violations)
	}
	if v.Location != relPath {
		t.Errorf("god-object violation location = %q, want %q", v.Location, relPath)
	}
}

func findViolationWithRule(violations []*dna.Violation, rule string) *dna.Violation {
	for _, v := range violations {
		if v.Rule == rule {
			return v
		}
	}
	return nil
}

func hasViolationWithRule(violations []*dna.Violation, rule string) bool {
	return findViolationWithRule(violations, rule) != nil
}

// --- Task 2.4: computeNestingAndParams ---

func TestComputeNestingAndParams(t *testing.T) {
	tests := []struct {
		name       string
		src        string
		startLine  int
		wantDepth  int
		wantParams int
		wantErr    bool
	}{
		{
			name: "shallow function with two params",
			src: "package p\n\nfunc add(a int, b int) int {\n" +
				"\treturn a + b\n" +
				"}\n",
			startLine:  3,
			wantDepth:  1,
			wantParams: 2,
		},
		{
			name: "deeply nested function",
			src: "package p\n\nfunc deep(x int) int {\n" + // line 3
				"\tif x > 0 {\n" + // depth 2
				"\t\tfor i := 0; i < x; i++ {\n" + // depth 3
				"\t\t\tif i%2 == 0 {\n" + // depth 4
				"\t\t\t\tif i%3 == 0 {\n" + // depth 5
				"\t\t\t\t\tx++\n" +
				"\t\t\t\t}\n" +
				"\t\t\t}\n" +
				"\t\t}\n" +
				"\t}\n" +
				"\treturn x\n" +
				"}\n",
			startLine:  3,
			wantDepth:  5,
			wantParams: 1,
		},
		{
			name: "Go method receiver excluded from param count",
			src: "package p\n\ntype T struct{}\n\nfunc (r *T) Do(a int, b int, c int) error {\n" +
				"\treturn nil\n" +
				"}\n",
			startLine:  5,
			wantDepth:  1,
			wantParams: 3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "sample.go")
			if err := os.WriteFile(path, []byte(tc.src), 0o644); err != nil {
				t.Fatalf("write sample file: %v", err)
			}

			depth, params, err := computeNestingAndParams(path, tc.startLine)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got none")
				}
				return
			}
			if err != nil {
				t.Fatalf("computeNestingAndParams: %v", err)
			}
			if depth != tc.wantDepth {
				t.Errorf("depth = %d, want %d", depth, tc.wantDepth)
			}
			if params != tc.wantParams {
				t.Errorf("params = %d, want %d", params, tc.wantParams)
			}
		})
	}

	t.Run("unreadable file returns error", func(t *testing.T) {
		_, _, err := computeNestingAndParams(filepath.Join(t.TempDir(), "does-not-exist.go"), 1)
		if err == nil {
			t.Fatal("expected error for unreadable file, got none")
		}
	})
}

// --- Task 2.5: deep-nesting / too-many-params violation insertion ---

func TestAuditCodeHealth_DeepNesting(t *testing.T) {
	s, projID, rootPath := newHealthTestStore(t)
	relPath := "pkg/nested.go"

	src := "package p\n\nfunc deep(x int) int {\n" + // line 3
		"\tif x > 0 {\n" +
		"\t\tfor i := 0; i < x; i++ {\n" +
		"\t\t\tif i%2 == 0 {\n" +
		"\t\t\t\tif i%3 == 0 {\n" +
		"\t\t\t\t\tx++\n" +
		"\t\t\t\t}\n" +
		"\t\t\t}\n" +
		"\t\t}\n" +
		"\t}\n" +
		"\treturn x\n" +
		"}\n" +
		"\nfunc shallow(y int) int {\n" + // line 16
		"\treturn y + 1\n" +
		"}\n"

	full := filepath.Join(rootPath, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	fileID := insertHealthSourceFile(t, s, projID, relPath, "domain")
	insertHealthASTNode(t, s, fileID, "function", "deep", 3)
	insertHealthASTNode(t, s, fileID, "function", "shallow", 16)

	ctx := context.Background()
	if err := s.AuditCodeHealth(ctx, projID); err != nil {
		t.Fatalf("AuditCodeHealth: %v", err)
	}

	violations := getViolationsRaw(t, s)

	deepFlagged := false
	shallowFlagged := false
	for _, v := range violations {
		if v.Rule != "code-health-deep-nesting" {
			continue
		}
		if strings.Contains(v.Message, "deep") {
			deepFlagged = true
		}
		if strings.Contains(v.Message, "shallow") {
			shallowFlagged = true
		}
	}

	if !deepFlagged {
		t.Errorf("expected 'deep' (nesting depth 5 > default 4) to be flagged as code-health-deep-nesting, got %+v", violations)
	}
	if shallowFlagged {
		t.Errorf("did not expect 'shallow' (nesting depth 1) to be flagged as code-health-deep-nesting")
	}
}

func TestAuditCodeHealth_NestingDataUnavailable_SkipsWithoutError(t *testing.T) {
	s, projID, rootPath := newHealthTestStore(t)
	relPath := "pkg/missing-on-disk.go"

	// Register the source_file/ast_node in the DB, but do NOT write the
	// file to disk — nesting/param evaluation must skip silently.
	fileID := insertHealthSourceFile(t, s, projID, relPath, "domain")
	insertHealthASTNode(t, s, fileID, "function", "ghostFn", 3)
	_ = rootPath

	ctx := context.Background()
	if err := s.AuditCodeHealth(ctx, projID); err != nil {
		t.Fatalf("AuditCodeHealth must not error when a node's file is unreadable, got: %v", err)
	}

	violations := getViolationsRaw(t, s)
	if hasViolationWithRule(violations, "code-health-deep-nesting") {
		t.Errorf("did not expect a deep-nesting violation for an unreadable file, got %+v", violations)
	}
	if hasViolationWithRule(violations, "code-health-too-many-params") {
		t.Errorf("did not expect a too-many-params violation for an unreadable file, got %+v", violations)
	}
}

func TestAuditCodeHealth_TooManyParams(t *testing.T) {
	s, projID, rootPath := newHealthTestStore(t)
	relPath := "pkg/params.go"

	src := "package p\n\n" +
		"func manyParams(a int, b int, c int, d int, e int, f int, g int) int {\n" + // line 3, 7 params
		"\treturn a + b + c + d + e + f + g\n" +
		"}\n" +
		"\ntype T struct{}\n" +
		"\nfunc (r *T) FewParams(a int, b int) int {\n" + // line 9, receiver + 2 params
		"\treturn a + b\n" +
		"}\n"

	full := filepath.Join(rootPath, relPath)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, []byte(src), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	fileID := insertHealthSourceFile(t, s, projID, relPath, "domain")
	insertHealthASTNode(t, s, fileID, "function", "manyParams", 3)
	insertHealthASTNode(t, s, fileID, "method", "FewParams", 8)

	ctx := context.Background()
	if err := s.AuditCodeHealth(ctx, projID); err != nil {
		t.Fatalf("AuditCodeHealth: %v", err)
	}

	violations := getViolationsRaw(t, s)

	manyFlagged := false
	fewFlagged := false
	for _, v := range violations {
		if v.Rule != "code-health-too-many-params" {
			continue
		}
		if strings.Contains(v.Message, "manyParams") {
			manyFlagged = true
		}
		if strings.Contains(v.Message, "FewParams") {
			fewFlagged = true
		}
	}

	if !manyFlagged {
		t.Errorf("expected 'manyParams' (7 params > default 5) to be flagged as code-health-too-many-params, got %+v", violations)
	}
	if fewFlagged {
		t.Errorf("did not expect 'FewParams' (receiver excluded, 2 declared params) to be flagged as code-health-too-many-params")
	}
}

// --- Task 2.6: GetFileLayers ---

func TestGetFileLayers(t *testing.T) {
	s, projID, _ := newHealthTestStore(t)

	insertHealthSourceFile(t, s, projID, "internal/store/sqlite.go", "store")
	insertHealthSourceFile(t, s, projID, "internal/mcp/tools.go", "mcp")
	insertHealthSourceFile(t, s, projID, "internal/dna/model.go", "dna")

	ctx := context.Background()
	got, err := s.GetFileLayers(ctx, projID, []string{"internal/store/sqlite.go", "internal/mcp/tools.go", "not/indexed.go"})
	if err != nil {
		t.Fatalf("GetFileLayers: %v", err)
	}

	want := map[string]string{
		"internal/store/sqlite.go": "store",
		"internal/mcp/tools.go":    "mcp",
	}
	if len(got) != len(want) {
		t.Fatalf("GetFileLayers() = %+v, want %+v", got, want)
	}
	for path, layer := range want {
		if got[path] != layer {
			t.Errorf("GetFileLayers()[%q] = %q, want %q", path, got[path], layer)
		}
	}
	if _, exists := got["not/indexed.go"]; exists {
		t.Errorf("expected non-indexed path to be absent from result, got %q", got["not/indexed.go"])
	}
}

func TestGetFileLayers_EmptyPaths(t *testing.T) {
	s, projID, _ := newHealthTestStore(t)
	ctx := context.Background()

	got, err := s.GetFileLayers(ctx, projID, []string{})
	if err != nil {
		t.Fatalf("GetFileLayers: %v", err)
	}
	if len(got) != 0 {
		t.Errorf("GetFileLayers() with empty paths = %+v, want empty map", got)
	}
}
