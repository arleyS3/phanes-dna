package rulestest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
	"gopkg.in/yaml.v3"
)

type Case struct {
	Name         string `yaml:"name"`
	Code         string `yaml:"code"`
	ShouldFail   bool   `yaml:"should_fail"`
	SourceLayer  string `yaml:"source_layer"`
	TargetLayer  string `yaml:"target_layer"`
	TargetSymbol string `yaml:"target_symbol"`
}

type Outcome struct {
	Name       string
	Expected   bool
	Detected   bool
	Passed     bool
	Violations int
}

type Report struct {
	Outcomes []Outcome
}

func (r Report) Failed() int {
	failed := 0
	for _, outcome := range r.Outcomes {
		if !outcome.Passed {
			failed++
		}
	}
	return failed
}

// RunFile executes each YAML case in a new in-memory store. Cases exercise the
// same import-based AuditArchitecture used by review, avoiding a parallel rule
// engine that could drift from production behavior.
func RunFile(path string) (Report, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Report{}, fmt.Errorf("read rule tests: %w", err)
	}
	var cases []Case
	if err := yaml.Unmarshal(data, &cases); err != nil {
		return Report{}, fmt.Errorf("parse rule tests: %w", err)
	}
	if len(cases) == 0 {
		return Report{}, fmt.Errorf("rule test file has no cases")
	}
	report := Report{Outcomes: make([]Outcome, 0, len(cases))}
	for _, testCase := range cases {
		outcome, err := runCase(testCase)
		if err != nil {
			return Report{}, fmt.Errorf("rule test %q: %w", testCase.Name, err)
		}
		report.Outcomes = append(report.Outcomes, outcome)
	}
	return report, nil
}

func runCase(testCase Case) (Outcome, error) {
	if testCase.Name == "" || strings.TrimSpace(testCase.Code) == "" {
		return Outcome{}, fmt.Errorf("name and code are required")
	}
	inferCaseDefaults(&testCase)
	if testCase.SourceLayer == "" || testCase.TargetLayer == "" || testCase.TargetSymbol == "" {
		return Outcome{}, fmt.Errorf("source_layer, target_layer and target_symbol are required (or use a name like 'Repository should not depend on UI')")
	}

	root, err := os.MkdirTemp("", "phanes-rules-test-*")
	if err != nil {
		return Outcome{}, err
	}
	defer os.RemoveAll(root)
	st, err := store.NewStore(":memory:")
	if err != nil {
		return Outcome{}, err
	}
	defer st.Close()
	ctx := context.Background()
	projectID, err := st.InsertProject(ctx, &dna.Project{Name: testCase.Name, RootPath: root})
	if err != nil {
		return Outcome{}, err
	}

	sourcePath := filepath.Join(root, "src", "main", "java", testCase.SourceLayer, "Subject.java")
	if err := os.MkdirAll(filepath.Dir(sourcePath), 0o755); err != nil {
		return Outcome{}, err
	}
	code := ensureImport(testCase.Code, testCase.TargetLayer, testCase.TargetSymbol)
	if err := os.WriteFile(sourcePath, []byte(code), 0o644); err != nil {
		return Outcome{}, err
	}
	source, err := analyzer.AnalyzeFile(sourcePath)
	if err != nil {
		return Outcome{}, err
	}
	source.Path = filepath.ToSlash(filepath.Join("src", "main", "java", testCase.SourceLayer, "Subject.java"))
	source.Layers = []string{testCase.SourceLayer}
	sourceID, err := st.InsertSourceFile(ctx, projectID, source)
	if err != nil {
		return Outcome{}, err
	}
	for i := range source.AST {
		if _, err := st.InsertASTNode(ctx, sourceID, nil, &source.AST[i]); err != nil {
			return Outcome{}, err
		}
	}
	_, err = st.InsertSourceFile(ctx, projectID, &dna.SourceFile{
		Path:   filepath.ToSlash(filepath.Join("src", "main", "java", testCase.TargetLayer, testCase.TargetSymbol+".java")),
		Layers: []string{testCase.TargetLayer}, Language: "java",
	})
	if err != nil {
		return Outcome{}, err
	}
	if _, err := st.InsertLayerRule(ctx, &dna.LayerRule{Layer: testCase.SourceLayer, TargetLayer: testCase.TargetLayer, Allowed: false, Severity: "error"}); err != nil {
		return Outcome{}, err
	}
	if err := st.AuditArchitecture(ctx, projectID); err != nil {
		return Outcome{}, err
	}
	var count int
	if err := st.RawDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM violations").Scan(&count); err != nil {
		return Outcome{}, err
	}
	detected := count > 0
	return Outcome{Name: testCase.Name, Expected: testCase.ShouldFail, Detected: detected, Passed: detected == testCase.ShouldFail, Violations: count}, nil
}

func ensureImport(code, targetLayer, targetSymbol string) string {
	importLine := fmt.Sprintf("import %s.%s;", targetLayer, targetSymbol)
	if strings.Contains(code, importLine) {
		return code
	}
	return importLine + "\n" + code
}

func inferCaseDefaults(testCase *Case) {
	parts := strings.Fields(strings.ToLower(testCase.Name))
	for index := 0; index+5 < len(parts); index++ {
		if parts[index+1] == "should" && parts[index+2] == "not" && (parts[index+3] == "depend" || parts[index+3] == "import") && parts[index+4] == "on" {
			testCase.SourceLayer = canonicalLayer(parts[index])
			target := strings.Trim(parts[index+5], ".:;,")
			if target == "" {
				return
			}
			testCase.TargetLayer = canonicalLayer(target)
			testCase.TargetSymbol = strings.ToUpper(target[:1]) + target[1:]
			return
		}
	}
}

func canonicalLayer(value string) string {
	switch strings.TrimSuffix(value, "s") {
	case "repo", "repository":
		return "repository"
	case "controller", "ui":
		return strings.TrimSuffix(value, "s")
	default:
		return strings.TrimSuffix(value, "s")
	}
}
