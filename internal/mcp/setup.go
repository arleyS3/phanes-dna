package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/mark3labs/mcp-go/mcp"
)

// ---- on-board types ----

// onBoardPreset describes a single architecture preset option.
type onBoardPreset struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Description string   `json:"description"`
	Rules       []string `json:"rules,omitempty"`
}

// onBoardChoice describes a named-choice group (language, commits).
type onBoardChoice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// onBoardResponse is the full JSON payload returned by onboard_rules.
type onBoardResponse struct {
	Status   string `json:"status"` // "needs_setup" or "already_configured"
	FilePath string `json:"file_path,omitempty"`

	// Populated when status = "already_configured"
	Summary *onBoardSummary `json:"summary,omitempty"`

	// Populated when status = "needs_setup"
	Detected           *onBoardDetected  `json:"detected,omitempty"`
	Architecture       *onBoardArchBlock `json:"architecture,omitempty"`
	LanguageOptions    []onBoardChoice   `json:"language_options,omitempty"`
	CommitOptions      []onBoardChoice   `json:"commit_options,omitempty"`
	CodeHealthDefaults map[string]int    `json:"code_health_defaults,omitempty"`
}

type onBoardSummary struct {
	Architecture string         `json:"architecture"`
	Language     string         `json:"language"`
	Commits      string         `json:"commits"`
	CodeHealth   map[string]int `json:"code_health"`
}

type onBoardDetected struct {
	Framework string `json:"framework"`
	Language  string `json:"language"`
}

type onBoardArchBlock struct {
	Presets []onBoardPreset `json:"presets"`
}

// ---- choices for setup_project_rules ----

// setupChoices is the JSON format of the "choices" parameter.
type setupChoices struct {
	Architecture string `json:"architecture"`
	Language     string `json:"language"`
	Commits      string `json:"commits"`
}

// ---- handler ----

// HandleOnboardRules detects the project setup state and returns structured
// options for the AI agent to present to the user.
func (h *DNAHandlers) HandleOnboardRules(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return mcp.NewToolResultText(marshalJSON(onBoardResponse{
			Status: "needs_setup",
			Detected: &onBoardDetected{
				Framework: dna.DetectFramework("."),
				Language:  dna.DetectLanguage(),
			},
			Architecture:       buildPresets(dna.DetectFramework(".")),
			LanguageOptions:    buildLanguageOptions(),
			CommitOptions:      buildCommitOptions(),
			CodeHealthDefaults: buildCodeHealthDefaults(),
		})), nil
	}

	rootPath := projects[0].RootPath
	mdPath := filepath.Join(rootPath, "PHANES_RULES.md")

	_, errStat := os.Stat(mdPath)
	if errStat != nil {
		// File does not exist → needs_setup
		return mcp.NewToolResultText(marshalJSON(onBoardResponse{
			Status: "needs_setup",
			Detected: &onBoardDetected{
				Framework: dna.DetectFramework(rootPath),
				Language:  dna.DetectLanguage(),
			},
			Architecture:       buildPresets(dna.DetectFramework(rootPath)),
			LanguageOptions:    buildLanguageOptions(),
			CommitOptions:      buildCommitOptions(),
			CodeHealthDefaults: buildCodeHealthDefaults(),
		})), nil
	}

	// File exists → read and summarise current config
	summary := readExistingConfigSummary(mdPath)
	return mcp.NewToolResultText(marshalJSON(onBoardResponse{
		Status:   "already_configured",
		FilePath: mdPath,
		Summary:  summary,
	})), nil
}

// ---- helpers ----

func buildPresets(framework string) *onBoardArchBlock {
	return &onBoardArchBlock{
		Presets: []onBoardPreset{
			{
				ID:          "backend-default",
				Label:       recommendedLabel(framework) + " (Recomendado)",
				Description: "Arquitectura sugerida para el stack detectado",
				Rules:       backendDefaultRules(framework),
			},
			{
				ID:          "clean-hexagonal",
				Label:       "Clean / Hexagonal",
				Description: "Dominio 100% aislado — no importa nada externo",
				Rules: []string{
					"`domain` cannot import `controller`",
					"`domain` cannot import `repository`",
					"`domain` cannot import `service`",
					"`repository` cannot import `controller`",
					"`service` cannot import `controller`",
				},
			},
			{
				ID:          "free",
				Label:       "Libre (sin restricciones)",
				Description: "Sin reglas de capas",
			},
		},
	}
}

func recommendedLabel(framework string) string {
	switch framework {
	case "React", "Next.js", "Angular":
		return "Frontend por capas"
	default:
		return "Backend por capas"
	}
}

func backendDefaultRules(framework string) []string {
	switch framework {
	case "React", "Next.js", "Angular":
		return []string{
			"`component` cannot import `page`",
			"`utility` cannot import `component`",
			"`hook` cannot import `page`",
		}
	default:
		return []string{
			"`domain` cannot import `controller`",
			"`domain` cannot import `repository`",
			"`repository` cannot import `controller`",
		}
	}
}

func buildLanguageOptions() []onBoardChoice {
	return []onBoardChoice{
		{ID: "en", Label: "Solo inglés (código y comentarios)"},
		{ID: "es", Label: "Código en inglés, comentarios en español"},
		{ID: "free", Label: "Sin restricciones de idioma"},
	}
}

func buildCommitOptions() []onBoardChoice {
	return []onBoardChoice{
		{ID: "conventional", Label: "Conventional Commits (feat, fix, refactor...)"},
		{ID: "gitmoji", Label: "Gitmoji (✨, 🐛, 🚀...)"},
		{ID: "free", Label: "Sin convenciones"},
	}
}

func buildCodeHealthDefaults() map[string]int {
	return map[string]int{
		"max_function_lines":      50,
		"max_functions_per_file":  20,
		"max_nesting_depth":       4,
		"max_params_per_function": 5,
	}
}

// readExistingConfigSummary reads an existing PHANES_RULES.md and extracts
// a best-effort summary of its current configuration.
func readExistingConfigSummary(mdPath string) *onBoardSummary {
	data, err := os.ReadFile(mdPath)
	if err != nil {
		return nil
	}

	content := string(data)
	summary := &onBoardSummary{
		CodeHealth: map[string]int{},
	}

	// Layer dependencies — simple heuristic: check which block isn't commented
	if strings.Contains(content, "`component`") || strings.Contains(content, "`page`") {
		summary.Architecture = "frontend-default"
	} else if strings.Contains(content, "`domain` cannot import `service`") {
		summary.Architecture = "clean-hexagonal"
	} else if strings.Contains(content, "No dependencies restricted") || strings.Contains(content, "no dependencies") {
		summary.Architecture = "free"
	} else {
		summary.Architecture = "backend-default"
	}

	// Language
	if strings.Contains(content, "MUST be in English only") || strings.Contains(content, "English only") {
		summary.Language = "en"
	} else if strings.Contains(content, "in Spanish") || strings.Contains(content, "comentarios en español") || strings.Contains(content, "Spanish comments") {
		summary.Language = "es"
	} else {
		summary.Language = "free"
	}

	// Commits
	if strings.Contains(content, "Conventional Commits") && !strings.Contains(content, "Gitmoji") {
		summary.Commits = "conventional"
	} else if strings.Contains(content, "Gitmoji") {
		summary.Commits = "gitmoji"
	} else {
		summary.Commits = "free"
	}

	return summary
}

// ---- markdown generation from choices ----

// GenerateRulesMarkdown produces the full PHANES_RULES.md content from
// structured choices (architecture, language, commits).
func GenerateRulesMarkdown(framework string, choices *setupChoices) string {
	var sb strings.Builder
	sb.WriteString("# Phanes DNA Project Rules & Conventions\n\n")

	sb.WriteString("## 1. Layer Dependencies\n")
	sb.WriteString("<!-- Rules for package imports. Format: `src` cannot/can import `tgt` -->\n")
	switch choices.Architecture {
	case "backend-default":
		for _, rule := range backendDefaultRules(framework) {
			sb.WriteString("- " + rule + "\n")
		}
	case "clean-hexagonal":
		sb.WriteString("- `domain` cannot import `controller`\n")
		sb.WriteString("- `domain` cannot import `repository`\n")
		sb.WriteString("- `domain` cannot import `service`\n")
		sb.WriteString("- `repository` cannot import `controller`\n")
		sb.WriteString("- `service` cannot import `controller`\n")
	default: // free
		sb.WriteString("<!-- No dependencies restricted -->\n")
	}
	sb.WriteString("\n")

	sb.WriteString("## 2. Code Conventions (LLM Evaluated)\n")
	sb.WriteString("<!-- Guidelines for code styling and comments -->\n")
	switch choices.Language {
	case "en":
		sb.WriteString("- Inline code comments and documentation MUST be in English only.\n")
	case "es":
		sb.WriteString("- Inline comments can be in Spanish, but code symbols (classes, functions) must be in English.\n")
	default:
		sb.WriteString("- No code commenting language restrictions.\n")
	}
	sb.WriteString("- Return clean error contexts instead of panic statements.\n")
	sb.WriteString("\n")

	sb.WriteString("## 3. Git Conventions (LLM Evaluated)\n")
	switch choices.Commits {
	case "conventional":
		sb.WriteString("- Commit messages must follow Conventional Commits specification.\n")
	case "gitmoji":
		sb.WriteString("- Commit messages must start with an appropriate Gitmoji emoji.\n")
	default:
		sb.WriteString("- No commit message naming restrictions.\n")
	}

	sb.WriteString("\n## 4. Code Health Thresholds\n")
	sb.WriteString("<!-- Configurable limits for code smell detection (long functions, God Objects, deep nesting, excessive params). -->\n")
	sb.WriteString("- `max_function_lines`: 50\n")
	sb.WriteString("- `max_functions_per_file`: 20\n")
	sb.WriteString("- `max_nesting_depth`: 4\n")
	sb.WriteString("- `max_params_per_function`: 5\n")

	return sb.String()
}

// ---- JSON util ----

func marshalJSON(v interface{}) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf(`{"error":"json marshal failed: %s"}`, err.Error())
	}
	return string(data)
}

// ---- setup_project_rules choices handler extension ----

// HandleSetupProjectRulesWithChoices is called by the extended
// HandleSetupProjectRules when the "choices" parameter is provided.
func (h *DNAHandlers) handleSetupFromChoices(ctx context.Context, choices *setupChoices, rootPath string) (*mcp.CallToolResult, error) {
	framework := dna.DetectFramework(rootPath)
	markdown := GenerateRulesMarkdown(framework, choices)

	mdPath := filepath.Join(rootPath, "PHANES_RULES.md")
	if err := os.WriteFile(mdPath, []byte(markdown), 0644); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to write PHANES_RULES.md: %v", err)), nil
	}

	if err := h.Store.SyncRulesFromMarkdown(ctx, mdPath); err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("rules written but sync failed: %v", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("✅ PHANES_RULES.md successfully created from choices at %s and synchronized.", mdPath)), nil
}
