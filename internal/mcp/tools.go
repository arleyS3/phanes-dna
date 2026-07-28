package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/observability"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
)

type HandlerOptions struct {
	ContextBudget int
	Compression   dna.CompressionOptions
	Metrics       *observability.Metrics
}

type DNAHandlers struct {
	Store         *store.Store
	ProjectID     int64
	ContextBudget int
	Compression   dna.CompressionOptions
	Metrics       *observability.Metrics
}

func NewDNAHandlers(st *store.Store, projectID int64) *DNAHandlers {
	return NewDNAHandlersWithOptions(st, projectID, HandlerOptions{})
}

func NewDNAHandlersWithOptions(st *store.Store, projectID int64, options HandlerOptions) *DNAHandlers {
	if options.ContextBudget <= 0 {
		options.ContextBudget = contextBudget()
	}
	if options.Compression.Language == "" {
		options.Compression.Language = "en"
	}
	if options.Metrics == nil {
		options.Metrics = observability.Default()
	}
	return &DNAHandlers{Store: st, ProjectID: projectID, ContextBudget: options.ContextBudget, Compression: options.Compression, Metrics: options.Metrics}
}

func (h *DNAHandlers) contextBudget() int {
	if h.ContextBudget > 0 {
		return h.ContextBudget
	}
	return contextBudget()
}

// formatCompactResult produces a compact output with [PHANES CONTEXT] budget header.
// When forImpact is true, edges are formatted as impact radius output (with L prefix).
func (h *DNAHandlers) formatCompactResult(symbol string, edges []dna.GraphCompactEdge, forImpact bool) *mcp.CallToolResult {
	body := dna.FormatCompactGraph(edges)
	if body == "" {
		return mcp.NewToolResultText(fmt.Sprintf("No results found for symbol '%s'.", symbol))
	}

	budget := h.contextBudget()

	// Reserve a safe overestimate for the header from the budget.
	// Max header: "[PHANES CONTEXT] budget=99999 tokens=99999 detail=compact truncated=true\n"
	// ~72 chars / ~18 tokens. Use 25 to be safe.
	const maxHeaderCost = 25
	payloadBudget := budget - maxHeaderCost
	if payloadBudget < 1 {
		payloadBudget = 1
	}

	bodyTokens := dna.EstimateTokens(body)
	truncated := false

	if bodyTokens > payloadBudget {
		body = dna.TruncateByTokens(body, payloadBudget)
		bodyTokens = dna.EstimateTokens(body)
		truncated = true
	}

	header := fmt.Sprintf(contextHeaderTemplate, budget, bodyTokens, "compact", truncated)
	return mcp.NewToolResultText(header + body)
}

// contextHeaderTemplate discloses the budget accounting to the agent so it knows
// whether detail was withheld. Its own token cost is reserved from the budget.
const contextHeaderTemplate = "[PHANES CONTEXT] budget=%d tokens=%d detail=%s truncated=%v\n"

// contextBudget resolves the hard token ceiling from PHANES_CONTEXT_BUDGET,
// falling back to dna.DefaultContextBudget when unset, non-numeric or non-positive.
func contextBudget() int {
	raw := strings.TrimSpace(os.Getenv("PHANES_CONTEXT_BUDGET"))
	if raw == "" {
		return dna.DefaultContextBudget
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return dna.DefaultContextBudget
	}
	return n
}

func (h *DNAHandlers) HandleGetProjectDNA(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var query string
	var conversationID string
	if args != nil {
		query, _ = args["query"].(string)
		conversationID, _ = args["conversation_id"].(string)
	}
	if query == "" {
		return mcp.NewToolResultError("missing required string parameter: query"), nil
	}

	// 1. Keyword search over symbol-level context cards.
	topChunks, err := h.Store.SearchText(ctx, query, 25)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("text search failed: %v", err)), nil
	}

	// 2. Threading: update conversation context if ID is provided
	if conversationID != "" {
		_ = h.Store.SaveConversationContext(ctx, conversationID, "", "")
	}

	// 3. Long-term memory: search relevant decisions
	decisions, _ := h.Store.GetArchitecturalDecisions(ctx, h.ProjectID, query)
	var decisionsPrefix string
	if len(decisions) > 0 {
		decisionsPrefix = "💡 [PAST ARCHITECTURAL DECISIONS]:\n"
		for _, dec := range decisions {
			decisionsPrefix += "- " + dec + "\n"
		}
		decisionsPrefix += "\n"
	}

	// Proactively warn the agent if PHANES_RULES.md is missing. Kept terse on
	// purpose: this warning is charged against the same token ceiling.
	//
	// The lookup is by the SERVED project id, not projects[0]. Reading the first
	// row made the warning describe an arbitrary project whenever the database
	// held more than one, so an agent could be told the rules were missing while
	// the file existed — inviting it to overwrite them.
	var warningPrefix string
	if project, errProj := h.Store.GetProject(ctx, h.ProjectID); errProj == nil && project != nil {
		mdPath := filepath.Join(project.RootPath, "PHANES_RULES.md")
		if _, errStat := os.Stat(mdPath); errStat != nil {
			warningPrefix = "🚨 PHANES: PHANES_RULES.md missing; run setup_project_rules.\n"
		}
	}

	// 4. Enforce the deterministic token ceiling over the WHOLE response.
	// Header, decisions and warning are charged first; when they do not fit they are dropped
	// in a fixed order (decisions, then warning, then header) so the ceiling always holds.
	budget := h.contextBudget()
	headerCost := dna.EstimateTokens(fmt.Sprintf(contextHeaderTemplate, budget, budget, dna.StageNoMemberAnnotations, true))
	warningCost := dna.EstimateTokens(warningPrefix)
	decisionsCost := dna.EstimateTokens(decisionsPrefix)

	withHeader := true

	switch {
	case headerCost+warningCost+decisionsCost+1 <= budget:
		// All fit.
	case headerCost+warningCost+1 <= budget:
		decisionsPrefix = ""
		decisionsCost = 0
	case headerCost+1 <= budget:
		decisionsPrefix = ""
		decisionsCost = 0
		warningPrefix = ""
		warningCost = 0
	default:
		decisionsPrefix = ""
		decisionsCost = 0
		warningPrefix = ""
		warningCost = 0
		withHeader = false
		headerCost = 0
	}

	payloadBudget := budget - headerCost - warningCost - decisionsCost
	if payloadBudget < 1 {
		payloadBudget = 1
	}

	result := dna.FitBudget(assembleCards(topChunks, payloadBudget), payloadBudget, query)
	h.Metrics.ObservePrune(result.Stage)

	body := result.Text
	if body == "" {
		body = "No relevant architectural context found for query."
	}

	header := ""
	if withHeader {
		header = fmt.Sprintf(contextHeaderTemplate, budget, result.Tokens, result.Stage, result.Truncated)
	}

	return mcp.NewToolResultText(decisionsPrefix + warningPrefix + header + body), nil
}

// assembleCards concatenates matched cards, dropping repeated file headers, and
// stops once the payload budget is spent.
//
// Whole cards beat a long list of file names: admitting every candidate and then
// letting the prune ladder strip all detail would return 25 file headers instead
// of the handful of complete signatures the agent actually needs. The first card
// is always admitted so FitBudget — not this function — owns the hard ceiling.
func assembleCards(chunks []*dna.Chunk, payloadBudget int) string {
	var lines []string
	seenHeader := make(map[string]bool)
	spent := 0

	for _, c := range chunks {
		var cardLines []string
		for _, line := range strings.Split(strings.TrimRight(c.Content, "\n"), "\n") {
			if strings.HasPrefix(line, dna.PrefixFile) {
				if seenHeader[line] {
					continue
				}
				seenHeader[line] = true
			}
			cardLines = append(cardLines, line)
		}
		if len(cardLines) == 0 {
			continue
		}

		cost := dna.EstimateTokens(strings.Join(cardLines, "\n"))
		if len(lines) > 0 && spent+cost > payloadBudget {
			break
		}
		lines = append(lines, cardLines...)
		spent += cost
	}

	return strings.Join(lines, "\n")
}

func (h *DNAHandlers) HandleReviewArchitecture(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	violations, err := h.Store.GetViolations(ctx)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to list violations: %v", err)), nil
	}

	if violations == nil {
		violations = []*dna.Violation{}
	}
	h.Metrics.ObserveViolations(violations)

	data, err := json.MarshalIndent(violations, "", "  ")
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to marshal violations to JSON: %v", err)), nil
	}

	return mcp.NewToolResultText(string(data)), nil
}

func (h *DNAHandlers) HandleSetupProjectRules(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	if args == nil {
		return mcp.NewToolResultError("missing required parameters: provide rules_markdown or choices"), nil
	}

	rulesMd, hasMarkdown := args["rules_markdown"].(string)
	choicesRaw, hasChoices := args["choices"].(string)

	// Mode 1: direct markdown (original behaviour)
	if hasMarkdown && rulesMd != "" {
		projects, err := h.Store.ListProjects(ctx)
		if err != nil || len(projects) == 0 {
			return mcp.NewToolResultError("no active project found in store to configure"), nil
		}
		proj := projects[0]
		mdPath := filepath.Join(proj.RootPath, "PHANES_RULES.md")
		if err := os.WriteFile(mdPath, []byte(rulesMd), 0644); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("failed to write PHANES_RULES.md: %v", err)), nil
		}
		if err := h.Store.SyncRulesFromMarkdown(ctx, mdPath); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("rules written to disk but SQLite sync failed: %v", err)), nil
		}
		return mcp.NewToolResultText(fmt.Sprintf("✅ PHANES_RULES.md successfully created/updated at %s and synchronized in database.", mdPath)), nil
	}

	// Mode 2: structured choices (JSON)
	if hasChoices && choicesRaw != "" {
		var choices setupChoices
		if err := json.Unmarshal([]byte(choicesRaw), &choices); err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("invalid choices JSON: %v", err)), nil
		}
		validArch := choices.Architecture == "backend-default" || choices.Architecture == "clean-hexagonal" || choices.Architecture == "free"
		validLang := choices.Language == "en" || choices.Language == "es" || choices.Language == "free"
		validCommit := choices.Commits == "conventional" || choices.Commits == "gitmoji" || choices.Commits == "free"
		if !validArch || !validLang || !validCommit {
			return mcp.NewToolResultError("invalid choices values: architecture must be one of [backend-default, clean-hexagonal, free]; language one of [en, es, free]; commits one of [conventional, gitmoji, free]"), nil
		}

		projects, err := h.Store.ListProjects(ctx)
		if err != nil || len(projects) == 0 {
			return mcp.NewToolResultError("no active project found in store to configure"), nil
		}
		result, err := h.handleSetupFromChoices(ctx, &choices, projects[0].RootPath)
		if err != nil {
			return nil, err
		}
		return result, nil
	}

	return mcp.NewToolResultError("provide either rules_markdown (string) or choices (JSON string)"), nil
}

func (h *DNAHandlers) HandleGetCallers(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var symbol, format string
	if args != nil {
		symbol, _ = args["symbol"].(string)
		format, _ = args["format"].(string)
	}
	if symbol == "" {
		return mcp.NewToolResultError("missing required string parameter: symbol"), nil
	}

	if format == "flat" {
		callers, err := h.Store.GetCallers(ctx, symbol)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("failed to get callers: %v", err)), nil
		}
		if len(callers) == 0 {
			return mcp.NewToolResultText(fmt.Sprintf("No callers or usages found for symbol '%s'.", symbol)), nil
		}
		var result string
		for _, c := range callers {
			result += fmt.Sprintf("- %s\n", c)
		}
		return mcp.NewToolResultText(result), nil
	}

	// Compact format (default)
	edges, err := h.Store.GetCallersCompact(ctx, symbol)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to get callers: %v", err)), nil
	}
	if len(edges) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No callers or usages found for symbol '%s'.", symbol)), nil
	}

	return h.formatCompactResult(symbol, edges, false), nil
}

func (h *DNAHandlers) HandleGetCallees(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var symbol, format string
	if args != nil {
		symbol, _ = args["symbol"].(string)
		format, _ = args["format"].(string)
	}
	if symbol == "" {
		return mcp.NewToolResultError("missing required string parameter: symbol"), nil
	}

	if format == "flat" {
		callees, err := h.Store.GetCallees(ctx, symbol)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("failed to get callees: %v", err)), nil
		}
		if len(callees) == 0 {
			return mcp.NewToolResultText(fmt.Sprintf("No callees or dependencies found for symbol '%s'.", symbol)), nil
		}
		var result string
		for _, c := range callees {
			result += fmt.Sprintf("- %s\n", c)
		}
		return mcp.NewToolResultText(result), nil
	}

	// Compact format (default)
	edges, err := h.Store.GetCalleesCompact(ctx, symbol)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to get callees: %v", err)), nil
	}
	if len(edges) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No callees or dependencies found for symbol '%s'.", symbol)), nil
	}

	return h.formatCompactResult(symbol, edges, false), nil
}

func (h *DNAHandlers) HandleGetImpactRadius(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var symbol, format string
	var levels int
	if args != nil {
		symbol, _ = args["symbol"].(string)
		if val, ok := args["levels"].(float64); ok {
			levels = int(val)
		}
		format, _ = args["format"].(string)
	}
	if symbol == "" {
		return mcp.NewToolResultError("missing required string parameter: symbol"), nil
	}
	if levels <= 0 {
		levels = 3
	}

	if format == "flat" {
		impact, err := h.Store.GetImpactRadius(ctx, symbol, levels)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("failed to get impact radius: %v", err)), nil
		}
		if len(impact) == 0 {
			return mcp.NewToolResultText(fmt.Sprintf("No transitive callers found for symbol '%s'.", symbol)), nil
		}
		var result string
		for _, path := range impact {
			result += fmt.Sprintf("%s\n", path)
		}
		return mcp.NewToolResultText(result), nil
	}

	// Compact format (default)
	edges, err := h.Store.GetImpactRadiusCompact(ctx, symbol, levels)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to get impact radius: %v", err)), nil
	}
	if len(edges) == 0 {
		return mcp.NewToolResultText(fmt.Sprintf("No transitive callers found for symbol '%s'.", symbol)), nil
	}

	return h.formatCompactResult(symbol, edges, true), nil
}

func (h *DNAHandlers) HandleValidateCode(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var filePath, content string
	if args != nil {
		filePath, _ = args["file_path"].(string)
		content, _ = args["content"].(string)
	}
	if filePath == "" || content == "" {
		return mcp.NewToolResultError("missing required parameter: file_path or content"), nil
	}

	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return mcp.NewToolResultError("no active project found in store to fetch conventions"), nil
	}
	projectRoot := projects[0].RootPath

	// 1. Validate imports
	violations := analyzer.ValidateImports(projectRoot, filePath, content)
	if len(violations) > 0 {
		return mcp.NewToolResultText(formatImportViolations(violations)), nil
	}

	// 2. Validate compilation
	compErrors, compErr := analyzer.ValidateCompilation(projectRoot, filePath, content)
	if compErr != nil {
		return mcp.NewToolResultError(fmt.Sprintf("internal sandbox error: %v", compErr)), nil
	}
	if len(compErrors) > 0 {
		return mcp.NewToolResultText(formatCompilationErrors(compErrors)), nil
	}

	// 3. Validate code health
	healthViolations := checkPreflightHealth(ctx, projectRoot, filePath, content)
	if len(healthViolations) > 0 {
		return mcp.NewToolResultText(formatHealthViolations(healthViolations)), nil
	}

	return mcp.NewToolResultText("✅ No dependency, compilation, or code health conflicts detected. Code compiles perfectly!"), nil
}

func (h *DNAHandlers) HandleGetContextTelepathy(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var activeFile string
	if args != nil {
		activeFile, _ = args["active_file"].(string)
	}
	if activeFile == "" {
		return mcp.NewToolResultError("missing required string parameter: active_file"), nil
	}

	budget := h.contextBudget()

	// 1. Check predicted_bundles table first
	bundle, err := h.Store.GetPredictedBundle(ctx, h.ProjectID, activeFile)
	if err == nil && bundle != "" {
		h.Metrics.ObserveCache(true)
		return mcp.NewToolResultText(bundle), nil
	}
	h.Metrics.ObserveCache(false)

	// 2. Fallback: dynamically predict context bundle
	bundle, err = h.Store.PredictContextBundle(ctx, h.ProjectID, activeFile, budget)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to predict context: %v", err)), nil
	}
	if bundle == "" {
		bundle = fmt.Sprintf("No telepathy context available for %s", activeFile)
	}

	return mcp.NewToolResultText(bundle), nil
}

func (h *DNAHandlers) HandleReadTelepathyContext(ctx context.Context, request mcp.ReadResourceRequest) ([]interface{}, error) {
	var triggerFile, bundle string
	err := h.Store.RawDB().QueryRowContext(ctx, `
		SELECT trigger_file, bundle_text FROM predicted_bundles
		WHERE project_id = ?
		ORDER BY updated_at DESC LIMIT 1
	`, h.ProjectID).Scan(&triggerFile, &bundle)
	if err != nil {
		bundle = "No telepathy context pre-warmed yet. Save or edit a file first."
	}

	return []interface{}{
		mcp.TextResourceContents{
			ResourceContents: mcp.ResourceContents{
				URI:      request.Params.URI,
				MIMEType: "text/plain",
			},
			Text: bundle,
		},
	}, nil
}

// HandleReadProjectOverview returns a Caveman-compressed project overview
// covering directory tree, source files, detected technologies, and PHANES_RULES.md.
func (h *DNAHandlers) HandleReadProjectOverview(ctx context.Context, request mcp.ReadResourceRequest) ([]interface{}, error) {
	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return []interface{}{
			mcp.TextResourceContents{
				ResourceContents: mcp.ResourceContents{
					URI:      request.Params.URI,
					MIMEType: "text/plain",
				},
				Text: "[PHANES CONTEXT] budget=0 tokens=0 detail=overview truncated=false\nNo active project found.",
			},
		}, nil
	}

	proj := projects[0]
	sourceFiles, _ := h.Store.GetSourceFilesByProject(ctx, h.ProjectID)
	overview := composeProjectOverview(proj, sourceFiles)

	// Caveman prose compression
	compressed := dna.CompressWithOptions(overview, dna.Aggressive, h.Compression)
	body := compressed.Text

	// Token budget with same pattern as formatCompactResult
	budget := h.contextBudget()
	const maxHeaderCost = 25
	payloadBudget := budget - maxHeaderCost
	if payloadBudget < 1 {
		payloadBudget = 1
	}

	bodyTokens := dna.EstimateTokens(body)
	truncated := false
	if bodyTokens > payloadBudget {
		body = dna.TruncateByTokens(body, payloadBudget)
		bodyTokens = dna.EstimateTokens(body)
		truncated = true
	}

	header := fmt.Sprintf(contextHeaderTemplate, budget, bodyTokens, "overview", truncated)
	return []interface{}{
		mcp.TextResourceContents{
			ResourceContents: mcp.ResourceContents{
				URI:      request.Params.URI,
				MIMEType: "text/plain",
			},
			Text: header + body,
		},
	}, nil
}

// composeProjectOverview assembles the raw project overview from file tree,
// source files, technologies, and architecture rules.
func composeProjectOverview(proj *dna.Project, sourceFiles []*dna.SourceFile) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("Project: %s\n", proj.Name))
	framework := dna.DetectFramework(proj.RootPath)
	if framework != "" && framework != "Generic Stack" {
		b.WriteString(fmt.Sprintf("Framework: %s\n", framework))
	}
	b.WriteString(fmt.Sprintf("Root: %s\n\n", proj.RootPath))

	// Directory tree
	b.WriteString("Directory Tree:\n")
	tree := buildDirTree(proj.RootPath)
	b.WriteString(tree)
	b.WriteByte('\n')

	// Source files list
	b.WriteString(fmt.Sprintf("Source Files (%d):\n", len(sourceFiles)))
	for _, sf := range sourceFiles {
		b.WriteString(fmt.Sprintf("  %s\n", sf.Path))
	}
	b.WriteByte('\n')

	// Technologies
	langs := detectLanguages(sourceFiles, proj.RootPath)
	b.WriteString(fmt.Sprintf("Technologies: %s\n", langs))

	// PHANES_RULES.md
	rulesText := readPHANESRulesMD(proj.RootPath)
	if rulesText != "" {
		b.WriteString("\nArchitecture Rules:\n")
		b.WriteString(rulesText)
	}

	return b.String()
}

// buildDirTree produces a compact indented directory tree for the project root.
// Hidden directories (dot-prefixed) are skipped.
func buildDirTree(rootPath string) string {
	var b strings.Builder
	_ = filepath.WalkDir(rootPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, err := filepath.Rel(rootPath, path)
		if err != nil || rel == "." {
			return nil
		}
		// Skip hidden dirs and files
		if strings.HasPrefix(d.Name(), ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		depth := 0
		for _, ch := range rel {
			if ch == os.PathSeparator {
				depth++
			}
		}
		indent := strings.Repeat("  ", depth)
		mark := "  "
		if d.IsDir() {
			mark += "📁"
		} else {
			mark += "📄"
		}
		b.WriteString(fmt.Sprintf("%s%s %s\n", indent, mark, d.Name()))
		return nil
	})
	return b.String()
}

// readPHANESRulesMD reads PHANES_RULES.md from the project root, returning
// its first 20 lines as a compact snippet.
func readPHANESRulesMD(rootPath string) string {
	rulesPath := filepath.Join(rootPath, "PHANES_RULES.md")
	data, err := os.ReadFile(rulesPath)
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) > 20 {
		lines = append(lines[:20], "… (truncated)")
	}
	return strings.Join(lines, "\n")
}

// detectLanguages identifies programming languages from source file extensions
// and config files. Returns a compact comma-separated string.
func detectLanguages(sourceFiles []*dna.SourceFile, rootPath string) string {
	seen := make(map[string]bool)
	var langs []string

	// Framework-level detection
	framework := dna.DetectFramework(rootPath)
	if framework != "" && framework != "Generic Stack" {
		// Framework implies language
		switch framework {
		case "Go":
			seen["Go"] = true
		case "Spring Boot", "Java Maven", "Java Gradle":
			seen["Java"] = true
		case "NestJS", "Next.js", "React", "Angular":
			seen["TypeScript"] = true
		case "Node.js (Generic)":
			seen["JavaScript"] = true
		}
	} else {
		// No framework detected, check for go.mod directly
		if _, err := os.Stat(filepath.Join(rootPath, "go.mod")); err == nil {
			seen["Go"] = true
		}
		if _, err := os.Stat(filepath.Join(rootPath, "Cargo.toml")); err == nil {
			seen["Rust"] = true
		}
		if _, err := os.Stat(filepath.Join(rootPath, "package.json")); err == nil {
			seen["JavaScript"] = true
		}
		if _, err := os.Stat(filepath.Join(rootPath, "pom.xml")); err == nil {
			seen["Java"] = true
		}
	}

	// Detect from source file extensions
	extLang := map[string]string{
		".go":    "Go",
		".java":  "Java",
		".kt":    "Kotlin",
		".py":    "Python",
		".ts":    "TypeScript",
		".tsx":   "TypeScript",
		".js":    "JavaScript",
		".jsx":   "JavaScript",
		".rs":    "Rust",
		".rb":    "Ruby",
		".php":   "PHP",
		".swift": "Swift",
		".c":     "C",
		".cpp":   "C++",
		".cs":    "C#",
	}

	for _, sf := range sourceFiles {
		ext := filepath.Ext(sf.Path)
		if lang, ok := extLang[ext]; ok {
			if !seen[lang] {
				seen[lang] = true
			}
		}
	}

	for lang := range seen {
		langs = append(langs, lang)
	}
	sort.Strings(langs)

	if len(langs) == 0 {
		return "Unknown"
	}
	return strings.Join(langs, ", ")
}

func (h *DNAHandlers) HandleRecordArchitecturalDecision(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var convID, decisionText, tags string
	if args != nil {
		convID, _ = args["conversation_id"].(string)
		decisionText, _ = args["decision_text"].(string)
		tags, _ = args["tags"].(string)
	}
	if decisionText == "" {
		return mcp.NewToolResultError("missing required string parameter: decision_text"), nil
	}

	err := h.Store.RecordArchitecturalDecision(ctx, h.ProjectID, convID, decisionText, tags)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to record decision: %v", err)), nil
	}

	return mcp.NewToolResultText("✅ Architectural decision recorded successfully in long-term memory!"), nil
}

func (h *DNAHandlers) HandleCreateCheckpoint(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var name string
	if args != nil {
		name, _ = args["checkpoint_name"].(string)
	}
	if name == "" {
		return mcp.NewToolResultError("missing required string parameter: checkpoint_name"), nil
	}

	err := h.Store.CreateCheckpoint(ctx, h.ProjectID, name)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to create checkpoint: %v", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("✅ Project state checkpoint '%s' created successfully!", name)), nil
}

func (h *DNAHandlers) HandleRestoreCheckpoint(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var name string
	if args != nil {
		name, _ = args["checkpoint_name"].(string)
	}
	if name == "" {
		return mcp.NewToolResultError("missing required string parameter: checkpoint_name"), nil
	}

	err := h.Store.RestoreCheckpoint(ctx, h.ProjectID, name)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to restore checkpoint: %v", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("✅ Project state successfully restored from checkpoint '%s'!", name)), nil
}

func (h *DNAHandlers) HandleListCheckpoints(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	checkpoints, err := h.Store.ListCheckpoints(ctx, h.ProjectID)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to list checkpoints: %v", err)), nil
	}

	if len(checkpoints) == 0 {
		return mcp.NewToolResultText("No saved checkpoints found for this project."), nil
	}

	var result string
	for _, name := range checkpoints {
		result += fmt.Sprintf("- %s\n", name)
	}
	return mcp.NewToolResultText(result), nil
}
