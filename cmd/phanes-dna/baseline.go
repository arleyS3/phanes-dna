package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/config"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/indexer"
	"github.com/arleyS3/phanes-dna/internal/store"
)

func compareRatchet(current, baseline []*dna.Violation, changedFiles []string) map[*dna.Violation]bool {
	type violationKey struct {
		file string
		rule string
	}
	baselineCounts := make(map[violationKey]int)
	for _, v := range baseline {
		if strings.HasPrefix(v.Rule, "code-health") {
			baselineCounts[violationKey{v.Location, v.Rule}]++
		}
	}

	changedMap := make(map[string]bool)
	for _, f := range changedFiles {
		changedMap[f] = true
	}

	currentCounts := make(map[violationKey]int)
	isNew := make(map[*dna.Violation]bool)

	for _, v := range current {
		if !strings.HasPrefix(v.Rule, "code-health") {
			isNew[v] = true // Architecture rules always block
			continue
		}
		if !changedMap[v.Location] {
			isNew[v] = false // Unchanged files never block on code health
			continue
		}
		key := violationKey{v.Location, v.Rule}
		currentCounts[key]++
		if currentCounts[key] > baselineCounts[key] {
			isNew[v] = true // New code-health violation
		} else {
			isNew[v] = false // Pre-existing code-health violation
		}
	}
	return isNew
}

func getBaselineViolations(ctx context.Context, cfg config.Config, baseRef string) ([]*dna.Violation, []string, error) {
	changedFiles, err := changedFilesSince(baseRef)
	if err != nil {
		return nil, nil, err
	}

	tmpDir, err := os.MkdirTemp("", "phanes-dna-baseline-*")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	if err := extractBaselineFiles(baseRef, changedFiles, tmpDir); err != nil {
		return nil, nil, err
	}

	violations, err := auditBaselineDirectory(ctx, cfg, tmpDir)
	return violations, changedFiles, err
}

func changedFilesSince(baseRef string) ([]string, error) {
	cmd := exec.Command("git", "diff", "--name-only", baseRef)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git diff: %w", err)
	}
	changedFiles := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(changedFiles) == 1 && changedFiles[0] == "" {
		changedFiles = nil
	}
	return changedFiles, nil
}

func extractBaselineFiles(baseRef string, changedFiles []string, tmpDir string) error {
	for _, relPath := range changedFiles {
		if relPath == "" || relPath == "PHANES_RULES.md" {
			continue
		}
		cmdShow := exec.Command("git", "show", fmt.Sprintf("%s:%s", baseRef, relPath))
		content, errShow := cmdShow.Output()
		if errShow != nil {
			continue
		}
		destPath := filepath.Join(tmpDir, relPath)
		if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
			return fmt.Errorf("mkdir: %w", err)
		}
		if err := os.WriteFile(destPath, content, 0644); err != nil {
			return fmt.Errorf("write temp file: %w", err)
		}
	}
	extractBaselineRules(baseRef, tmpDir)
	return nil
}

func extractBaselineRules(baseRef, tmpDir string) {
	cmdRules := exec.Command("git", "show", fmt.Sprintf("%s:PHANES_RULES.md", baseRef))
	rulesContent, errRules := cmdRules.Output()
	if errRules == nil {
		_ = os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), rulesContent, 0644)
	} else {
		activeRules, errActive := os.ReadFile("PHANES_RULES.md")
		if errActive == nil {
			_ = os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), activeRules, 0644)
		}
	}
}

func auditBaselineDirectory(ctx context.Context, cfg config.Config, tmpDir string) ([]*dna.Violation, error) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		return nil, fmt.Errorf("new memory store: %w", err)
	}
	defer st.Close()

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "baseline", RootPath: tmpDir, DetectedAt: time.Now()})
	if err != nil {
		return nil, fmt.Errorf("insert baseline project: %w", err)
	}

	_, errIndex := indexer.Index(ctx, st, projID, tmpDir, indexer.Options{
		ExcludePatterns: cfg.Analysis.ExcludePatterns,
		ParallelWorkers: cfg.Analysis.ParallelWorkers,
	})
	if errIndex != nil {
		return nil, fmt.Errorf("index baseline: %w", errIndex)
	}

	return runBaselineAudit(ctx, st, projID, tmpDir)
}

func runBaselineAudit(ctx context.Context, st *store.Store, projID int64, tmpDir string) ([]*dna.Violation, error) {
	rulesMdPath := filepath.Join(tmpDir, "PHANES_RULES.md")
	if _, errStat := os.Stat(rulesMdPath); errStat == nil {
		_ = st.SyncRulesFromMarkdown(ctx, rulesMdPath)
	}
	if errHealth := st.AuditCodeHealth(ctx, projID); errHealth != nil {
		return nil, fmt.Errorf("audit baseline health: %w", errHealth)
	}

	rows, errQuery := st.RawDB().QueryContext(ctx,
		`SELECT file, severity, rule_ref, recommendation, line, from_class, to_class FROM violations ORDER BY id`)
	if errQuery != nil {
		return nil, fmt.Errorf("list baseline violations: %w", errQuery)
	}
	defer rows.Close()

	var baselineViolations []*dna.Violation
	for rows.Next() {
		var v dna.Violation
		var line int
		var fromClass, toClass string
		if err := rows.Scan(&v.Location, &v.Severity, &v.Rule, &v.Message, &line, &fromClass, &toClass); err != nil {
			return nil, fmt.Errorf("scan baseline violation: %w", err)
		}
		v.Line = line
		if strings.HasPrefix(v.Rule, "code-health") {
			v.Function = fromClass
		}
		baselineViolations = append(baselineViolations, &v)
	}
	return baselineViolations, nil
}
