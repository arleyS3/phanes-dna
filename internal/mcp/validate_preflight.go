package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/config"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/indexer"
	"github.com/arleyS3/phanes-dna/internal/store"
)

// checkContentCodeHealth realiza la auditoría de code-health sobre el contenido
// propuesto de un archivo de manera pre-flight (sin escribir en el proyecto real).
func checkContentCodeHealth(ctx context.Context, projectRoot, filePath, content string, excludePatterns []string) ([]*dna.Violation, error) {
	tmpDir, err := os.MkdirTemp("", "phanes-validate-preflight-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := writeTempPreflightFiles(tmpDir, filePath, content, projectRoot); err != nil {
		return nil, err
	}

	st, err := store.NewStore(":memory:")
	if err != nil {
		return nil, fmt.Errorf("new memory store: %w", err)
	}
	defer st.Close()

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "validate", RootPath: tmpDir, DetectedAt: time.Now()})
	if err != nil {
		return nil, fmt.Errorf("insert project: %w", err)
	}

	_, errIndex := indexer.Index(ctx, st, projID, tmpDir, indexer.Options{
		ExcludePatterns: excludePatterns,
		ParallelWorkers: 1,
	})
	if errIndex != nil {
		return nil, fmt.Errorf("index: %w", errIndex)
	}

	return runPreflightAudit(ctx, st, projID, tmpDir, filePath)
}

func writeTempPreflightFiles(tmpDir, filePath, content, projectRoot string) error {
	rulesPath := filepath.Join(projectRoot, "PHANES_RULES.md")
	if rulesBytes, errRules := os.ReadFile(rulesPath); errRules == nil {
		_ = os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), rulesBytes, 0644)
	}

	destPath := filepath.Join(tmpDir, filePath)
	if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
		return fmt.Errorf("mkdir: %w", err)
	}
	if err := os.WriteFile(destPath, []byte(content), 0644); err != nil {
		return fmt.Errorf("write file: %w", err)
	}
	return nil
}

func runPreflightAudit(ctx context.Context, st *store.Store, projID int64, tmpDir, filePath string) ([]*dna.Violation, error) {
	rulesMdPath := filepath.Join(tmpDir, "PHANES_RULES.md")
	if _, errStat := os.Stat(rulesMdPath); errStat == nil {
		_ = st.SyncRulesFromMarkdown(ctx, rulesMdPath)
	}
	if errHealth := st.AuditCodeHealth(ctx, projID); errHealth != nil {
		return nil, fmt.Errorf("audit health: %w", errHealth)
	}

	rows, errQuery := st.RawDB().QueryContext(ctx,
		`SELECT id, file, severity, rule_ref, recommendation, line, from_class, to_class FROM violations ORDER BY id`)
	if errQuery != nil {
		return nil, fmt.Errorf("query violations: %w", errQuery)
	}
	defer rows.Close()

	var violations []*dna.Violation
	for rows.Next() {
		var v dna.Violation
		var line int
		var fromClass, toClass string
		if err := rows.Scan(&v.ID, &v.Location, &v.Severity, &v.Rule, &v.Message, &line, &fromClass, &toClass); err != nil {
			return nil, fmt.Errorf("scan violation: %w", err)
		}
		v.Line = line
		if strings.HasPrefix(v.Rule, "code-health") {
			v.Function = fromClass
		}
		violations = append(violations, &v)
	}

	st.EnrichViolations(ctx, violations, tmpDir)
	for _, v := range violations {
		v.Location = filePath
	}

	return violations, nil
}

func formatImportViolations(violations []string) string {
	resText := "🚨 [PHANES IMPORT VIOLATIONS DETECTED]:\n"
	for _, v := range violations {
		resText += fmt.Sprintf("- %s\n", v)
	}
	return resText
}

func formatCompilationErrors(compErrors []string) string {
	resText := "🚨 [PHANES COMPILATION ERRORS DETECTED]:\n"
	for _, e := range compErrors {
		resText += fmt.Sprintf("- %s\n", e)
	}
	return resText
}

func formatHealthViolations(healthViolations []*dna.Violation) string {
	resText := "🚨 [PHANES CODE HEALTH VIOLATIONS DETECTED]:\n"
	for _, v := range healthViolations {
		resText += fmt.Sprintf("- %s: %s (Location: %s:%d)\n", v.Rule, v.Message, v.Location, v.Line)
	}
	return resText
}

func checkPreflightHealth(ctx context.Context, projectRoot, filePath, content string) []*dna.Violation {
	cfg, errCfg := config.Load(projectRoot)
	var excludePatterns []string
	if errCfg == nil {
		excludePatterns = cfg.Analysis.ExcludePatterns
	}
	healthViolations, errHealth := checkContentCodeHealth(ctx, projectRoot, filePath, content, excludePatterns)
	if errHealth != nil {
		return nil
	}
	return healthViolations
}
