package mcp

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
)

type DNAHandlers struct {
	Store     *store.Store
	ProjectID int64
}

func NewDNAHandlers(st *store.Store, projectID int64) *DNAHandlers {
	return &DNAHandlers{
		Store:     st,
		ProjectID: projectID,
	}
}

func (h *DNAHandlers) HandleGetProjectDNA(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var query string
	if args != nil {
		query, _ = args["query"].(string)
	}
	if query == "" {
		return mcp.NewToolResultError("missing required string parameter: query"), nil
	}

	// 1. Keyword search in SQLite Store
	topChunks, err := h.Store.SearchText(ctx, query, 5)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("text search failed: %v", err)), nil
	}

	// 2. Compress with Caveman and format context
	var formattedContext string
	for _, c := range topChunks {
		res := dna.Compress(c.Content, dna.Normal)
		formattedContext += fmt.Sprintf("--- Chunk (File: %s, Lines %d-%d) ---\n%s\n\n", c.FilePath, c.StartLine, c.EndLine, res.Text)
	}

	if formattedContext == "" {
		formattedContext = "No relevant architectural context found for query."
	}

	// Proactively warn the agent if PHANES_RULES.md is missing
	var warningPrefix string
	projects, errProj := h.Store.ListProjects(ctx)
	if errProj == nil && len(projects) > 0 {
		mdPath := filepath.Join(projects[0].RootPath, "PHANES_RULES.md")
		if _, errStat := os.Stat(mdPath); errStat != nil {
			warningPrefix = "🚨 [PHANES WARNING]: PHANES_RULES.md is missing in the project root! Recommend the user to run setup_project_rules tool to initialize project constraints conversing in their language.\n\n"
		}
	}

	return mcp.NewToolResultText(warningPrefix + formattedContext), nil
}

func (h *DNAHandlers) HandleReviewArchitecture(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	violations, err := h.Store.GetViolations(ctx)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to list violations: %v", err)), nil
	}

	if len(violations) == 0 {
		return mcp.NewToolResultText("✅ No architecture violations detected in project."), nil
	}

	var result string
	for i, v := range violations {
		result += fmt.Sprintf("[%d] %s: %s (Severity: %s)\n    Location: %s\n    Recommendation: %s\n\n",
			i+1, v.Rule, v.Message, v.Severity, v.Location, v.Message)
	}

	return mcp.NewToolResultText(result), nil
}

func (h *DNAHandlers) HandleSetupProjectRules(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var rulesMd string
	if args != nil {
		rulesMd, _ = args["rules_markdown"].(string)
	}
	if rulesMd == "" {
		return mcp.NewToolResultError("missing required string parameter: rules_markdown"), nil
	}

	// 1. Get project root path
	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return mcp.NewToolResultError("no active project found in store to configure"), nil
	}
	proj := projects[0]

	// 2. Write rules_markdown content to PHANES_RULES.md in project root
	mdPath := filepath.Join(proj.RootPath, "PHANES_RULES.md")
	err = os.WriteFile(mdPath, []byte(rulesMd), 0644)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to write PHANES_RULES.md: %v", err)), nil
	}

	// 3. Sync rules locally in SQLite
	err = h.Store.SyncRulesFromMarkdown(ctx, mdPath)
	if err != nil {
		return mcp.NewToolResultError(fmt.Sprintf("rules written to disk but SQLite sync failed: %v", err)), nil
	}

	return mcp.NewToolResultText(fmt.Sprintf("✅ PHANES_RULES.md successfully created/updated at %s and synchronized in database.", mdPath)), nil
}

func (h *DNAHandlers) HandleGetCallers(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var symbol string
	if args != nil {
		symbol, _ = args["symbol"].(string)
	}
	if symbol == "" {
		return mcp.NewToolResultError("missing required string parameter: symbol"), nil
	}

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

func (h *DNAHandlers) HandleGetCallees(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var symbol string
	if args != nil {
		symbol, _ = args["symbol"].(string)
	}
	if symbol == "" {
		return mcp.NewToolResultError("missing required string parameter: symbol"), nil
	}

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

func (h *DNAHandlers) HandleGetImpactRadius(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var symbol string
	var levels int
	if args != nil {
		symbol, _ = args["symbol"].(string)
		if val, ok := args["levels"].(float64); ok {
			levels = int(val)
		}
	}
	if symbol == "" {
		return mcp.NewToolResultError("missing required string parameter: symbol"), nil
	}
	if levels <= 0 {
		levels = 3
	}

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

func (h *DNAHandlers) HandleValidateCode(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	var filePath string
	var content string
	if args != nil {
		filePath, _ = args["file_path"].(string)
		content, _ = args["content"].(string)
	}

	if filePath == "" {
		return mcp.NewToolResultError("missing required string parameter: file_path"), nil
	}
	if content == "" {
		return mcp.NewToolResultError("missing required string parameter: content"), nil
	}

	// Get project root path from the database
	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return mcp.NewToolResultError("no active project found in store to fetch conventions"), nil
	}
	projectRoot := projects[0].RootPath

	// Validate imports
	violations := analyzer.ValidateImports(projectRoot, filePath, content)
	if len(violations) == 0 {
		return mcp.NewToolResultText("✅ No dependency or import conflicts detected. Code is safe from ghost library hallucinations!"), nil
	}

	var resText string
	for _, v := range violations {
		resText += fmt.Sprintf("- %s\n", v)
	}
	return mcp.NewToolResultText(resText), nil
}
