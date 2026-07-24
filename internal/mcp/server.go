package mcp

import (
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// ServeStdio starts an MCP stdio server registered with Phanes DNA tools.
func ServeStdio(st *store.Store, projectID int64) error {
	s := server.NewMCPServer("phanes-dna", "0.1.0")

	handlers := NewDNAHandlers(st, projectID)

	// Tool 1: get_project_dna
	toolDNA := mcp.NewTool("get_project_dna",
		mcp.WithDescription("Query indexed architecture rules, AST definitions, and design context via local keyword search"),
		mcp.WithString("query", mcp.Required(), mcp.Description("Architecture query or concept search")),
	)
	s.AddTool(toolDNA, handlers.HandleGetProjectDNA)

	// Tool 2: review_architecture
	toolReview := mcp.NewTool("review_architecture",
		mcp.WithDescription("Inspect project layer dependencies and report architecture violations"),
	)
	s.AddTool(toolReview, handlers.HandleReviewArchitecture)

	// Tool 3: setup_project_rules
	toolSetupRules := mcp.NewTool("setup_project_rules",
		mcp.WithDescription("Write or update PHANES_RULES.md in the project root containing architectural dependencies and conventions, and sync rules dynamically in SQLite"),
		mcp.WithString("rules_markdown", mcp.Required(), mcp.Description("Markdown content conforming to the PHANES_RULES.md structure")),
	)
	s.AddTool(toolSetupRules, handlers.HandleSetupProjectRules)

	// Tool 4: get_callers
	toolCallers := mcp.NewTool("get_callers",
		mcp.WithDescription("Find what functions or methods call or use a specific symbol"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("The symbol name to find callers for")),
	)
	s.AddTool(toolCallers, handlers.HandleGetCallers)

	// Tool 5: get_callees
	toolCallees := mcp.NewTool("get_callees",
		mcp.WithDescription("Find what functions or structs a specific symbol calls or uses"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("The symbol name to find callees for")),
	)
	s.AddTool(toolCallees, handlers.HandleGetCallees)

	// Tool 6: get_impact_radius
	toolImpact := mcp.NewTool("get_impact_radius",
		mcp.WithDescription("Trace transitive caller dependencies (blast radius) for a symbol up to N levels"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("The symbol name to trace")),
		mcp.WithNumber("levels", mcp.Description("Transitive recursion levels (default 3)")),
	)
	s.AddTool(toolImpact, handlers.HandleGetImpactRadius)

	// Tool 7: validate_code
	toolValidate := mcp.NewTool("validate_code",
		mcp.WithDescription("Proactively validate proposed file content and imports (Java, Go, JS/TS) against project dependency constraints before saving to prevent ghost package/library hallucinations"),
		mcp.WithString("file_path", mcp.Required(), mcp.Description("The destination path of the file to validate")),
		mcp.WithString("content", mcp.Required(), mcp.Description("The proposed source code content of the file")),
	)
	s.AddTool(toolValidate, handlers.HandleValidateCode)

	// Tool 8: get_context_telepathy
	toolTelepathy := mcp.NewTool("get_context_telepathy",
		mcp.WithDescription("Get the pre-warmed predictive context bundle for the currently active file in the editor"),
		mcp.WithString("active_file", mcp.Required(), mcp.Description("The relative file path of the currently active editor file")),
	)
	s.AddTool(toolTelepathy, handlers.HandleGetContextTelepathy)

	// Resource 1: telepathy://context
	resTelepathy := mcp.NewResource("telepathy://context", "Latest Predictive Context",
		mcp.WithMIMEType("text/plain"),
		mcp.WithResourceDescription("Returns the pre-warmed Caveman bundle of the class/struct most likely to be queried next based on real-time editor mutations"),
	)
	s.AddResource(resTelepathy, handlers.HandleReadTelepathyContext)

	return server.ServeStdio(s)
}
