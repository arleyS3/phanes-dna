package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateRulesMarkdown_BackendDefault(t *testing.T) {
	choices := &setupChoices{
		Architecture: "backend-default",
		Language:     "es",
		Commits:      "conventional",
	}
	md := GenerateRulesMarkdown("Go", choices)

	if !strings.Contains(md, "domain") {
		t.Error("expected backend-default rules to mention 'domain'")
	}
	if !strings.Contains(md, "Conventional Commits") {
		t.Error("expected conventional commit rule")
	}
	if !strings.Contains(md, "in Spanish") {
		t.Error("expected Spanish comment rule")
	}
	if !strings.Contains(md, "max_function_lines") {
		t.Error("expected code health thresholds section")
	}
}

func TestGenerateRulesMarkdown_CleanHexagonal(t *testing.T) {
	choices := &setupChoices{
		Architecture: "clean-hexagonal",
		Language:     "en",
		Commits:      "conventional",
	}
	md := GenerateRulesMarkdown("Spring Boot", choices)

	if !strings.Contains(md, "domain") {
		t.Error("expected hexagonal rules to mention 'domain'")
	}
	if !strings.Contains(md, "cannot import `service`") {
		t.Error("expected hexagonal rules to block service imports in domain")
	}
	if !strings.Contains(md, "MUST be in English only") {
		t.Error("expected English-only comment rule")
	}
}

func TestGenerateRulesMarkdown_Free(t *testing.T) {
	choices := &setupChoices{
		Architecture: "free",
		Language:     "free",
		Commits:      "free",
	}
	md := GenerateRulesMarkdown("Go", choices)

	if strings.Contains(md, "cannot import") {
		t.Error("free architecture should not have import restrictions")
	}
	if strings.Contains(md, "MUST be") {
		t.Error("free language should not have language restrictions")
	}
	if strings.Contains(md, "must follow") {
		t.Error("free commits should not have commit restrictions")
	}
}

func TestGenerateRulesMarkdown_FrontendFramework(t *testing.T) {
	choices := &setupChoices{
		Architecture: "backend-default",
		Language:     "en",
		Commits:      "conventional",
	}
	md := GenerateRulesMarkdown("React", choices)

	if !strings.Contains(md, "component") {
		t.Error("expected frontend rules to mention 'component'")
	}
	if !strings.Contains(md, "page") {
		t.Error("expected frontend rules to mention 'page'")
	}
}

func TestGenerateRulesMarkdown_Gitmoji(t *testing.T) {
	choices := &setupChoices{
		Architecture: "free",
		Language:     "free",
		Commits:      "gitmoji",
	}
	md := GenerateRulesMarkdown("Go", choices)

	if !strings.Contains(md, "Gitmoji") {
		t.Error("expected Gitmoji commit rule")
	}
}

func TestGenerateRulesMarkdown_ProducesValidFile(t *testing.T) {
	choices := &setupChoices{
		Architecture: "backend-default",
		Language:     "es",
		Commits:      "conventional",
	}

	md := GenerateRulesMarkdown("Go", choices)

	// Should be a full markdown file with all 4 sections
	sections := []string{"## 1. Layer Dependencies", "## 2. Code Conventions", "## 3. Git Conventions", "## 4. Code Health Thresholds"}
	for _, s := range sections {
		if !strings.Contains(md, s) {
			t.Errorf("expected section %q in generated markdown", s)
		}
	}

	// Should start with a heading
	if !strings.HasPrefix(md, "# Phanes DNA") {
		t.Error("generated markdown should start with project rules heading")
	}
}

func TestReadExistingConfigSummary_BackendDefault(t *testing.T) {
	// Create a temp rules file to simulate a configured project
	tmpDir := t.TempDir()
	mdPath := filepath.Join(tmpDir, "PHANES_RULES.md")
	content := `# Phanes DNA Project Rules & Conventions

## 1. Layer Dependencies
- ` + "`domain`" + ` cannot import ` + "`controller`" + `

## 2. Code Conventions
- Inline comments can be in Spanish, but code symbols must be in English.

## 3. Git Conventions
- Commit messages must follow Conventional Commits specification.

## 4. Code Health Thresholds
- ` + "`max_function_lines`: 50"
	if err := os.WriteFile(mdPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	summary := readExistingConfigSummary(mdPath)
	if summary == nil {
		t.Fatal("expected non-nil summary")
	}
	if summary.Architecture != "backend-default" {
		t.Errorf("expected backend-default architecture, got %s", summary.Architecture)
	}
	if summary.Language != "es" {
		t.Errorf("expected es language, got %s", summary.Language)
	}
	if summary.Commits != "conventional" {
		t.Errorf("expected conventional commits, got %s", summary.Commits)
	}
}

func TestReadExistingConfigSummary_Hexagonal(t *testing.T) {
	tmpDir := t.TempDir()
	mdPath := filepath.Join(tmpDir, "PHANES_RULES.md")
	content := `# Phanes DNA Project Rules & Conventions

## 1. Layer Dependencies
- ` + "`domain`" + ` cannot import ` + "`service`" + `
`
	if err := os.WriteFile(mdPath, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	summary := readExistingConfigSummary(mdPath)
	if summary == nil {
		t.Fatal("expected non-nil summary")
	}
	if summary.Architecture != "clean-hexagonal" {
		t.Errorf("expected clean-hexagonal architecture, got %s", summary.Architecture)
	}
}

func TestReadExistingConfigSummary_NonExistentFile(t *testing.T) {
	summary := readExistingConfigSummary("/nonexistent/PHANES_RULES.md")
	if summary != nil {
		t.Error("expected nil summary for non-existent file")
	}
}

func TestBuildPresets_ContainsAllOptions(t *testing.T) {
	block := buildPresets("Go")
	if len(block.Presets) != 3 {
		t.Errorf("expected 3 presets, got %d", len(block.Presets))
	}

	ids := make(map[string]bool)
	for _, p := range block.Presets {
		ids[p.ID] = true
	}
	for _, id := range []string{"backend-default", "clean-hexagonal", "free"} {
		if !ids[id] {
			t.Errorf("missing preset id: %s", id)
		}
	}
}

func TestBuildPresets_FrontendHasCorrectRules(t *testing.T) {
	block := buildPresets("React")
	for _, p := range block.Presets {
		if p.ID == "backend-default" {
			if len(p.Rules) == 0 {
				t.Error("frontend preset should have rules")
			}
			hasComponent := false
			for _, r := range p.Rules {
				if strings.Contains(r, "component") {
					hasComponent = true
					break
				}
			}
			if !hasComponent {
				t.Error("frontend preset should include component rules")
			}
		}
	}
}

func TestBuildLanguageOptions(t *testing.T) {
	opts := buildLanguageOptions()
	if len(opts) != 3 {
		t.Errorf("expected 3 language options, got %d", len(opts))
	}
}

func TestBuildCommitOptions(t *testing.T) {
	opts := buildCommitOptions()
	if len(opts) != 3 {
		t.Errorf("expected 3 commit options, got %d", len(opts))
	}
}

func TestBuildCodeHealthDefaults(t *testing.T) {
	defaults := buildCodeHealthDefaults()
	expectedKeys := []string{"max_function_lines", "max_functions_per_file", "max_nesting_depth", "max_params_per_function"}
	for _, k := range expectedKeys {
		if _, ok := defaults[k]; !ok {
			t.Errorf("missing code health key: %s", k)
		}
	}
	if defaults["max_function_lines"] != 50 {
		t.Errorf("expected max_function_lines=50, got %d", defaults["max_function_lines"])
	}
}

func TestMarshalJSON(t *testing.T) {
	result := marshalJSON(map[string]string{"foo": "bar"})
	if !strings.Contains(result, `"foo"`) || !strings.Contains(result, `"bar"`) {
		t.Errorf("unexpected JSON output: %s", result)
	}
}

func TestMarshalJSON_Error(t *testing.T) {
	// channels can't be marshalled
	result := marshalJSON(make(chan int))
	if !strings.Contains(result, "error") {
		t.Error("expected error message in output")
	}
}
