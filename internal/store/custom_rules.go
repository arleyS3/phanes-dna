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
		`SELECT file, severity, rule_ref, recommendation FROM violations ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list violations: %w", err)
	}
	defer rows.Close()
	var violations []*dna.Violation
	for rows.Next() {
		var violation dna.Violation
		if err := rows.Scan(&violation.Location, &violation.Severity, &violation.Rule, &violation.Message); err != nil {
			return nil, fmt.Errorf("scan violation: %w", err)
		}
		violations = append(violations, &violation)
	}
	return violations, rows.Err()
}

func ruleMarkdownFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat custom rules path: %w", err)
	}
	if !info.IsDir() {
		if strings.EqualFold(filepath.Ext(path), ".md") {
			return []string{path}, nil
		}
		return nil, fmt.Errorf("custom rules file must have a .md extension")
	}
	var files []string
	err = filepath.WalkDir(path, func(candidate string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(candidate), ".md") {
			files = append(files, candidate)
		}
		return nil
	})
	return files, err
}
