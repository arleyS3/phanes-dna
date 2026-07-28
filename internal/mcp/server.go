package mcp

import (
	"context"
	"sync"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/observability"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
)

type ServerOptions struct {
	Timeout            time.Duration
	RateLimitPerMinute int
	ContextBudget      int
	Compression        dna.CompressionOptions
	Metrics            *observability.Metrics
}

type toolHandler = server.ToolHandlerFunc

type rateLimiter struct {
	mu     sync.Mutex
	limit  int
	window time.Time
	used   int
}

func (l *rateLimiter) allow(now time.Time) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.window.IsZero() || now.Sub(l.window) >= time.Minute {
		l.window, l.used = now, 0
	}
	if l.used >= l.limit {
		return false
	}
	l.used++
	return true
}

// ServeStdio starts the backwards-compatible MCP stdio server with safe defaults.
func ServeStdio(st *store.Store, projectID int64) error {
	return ServeStdioWithOptions(st, projectID, ServerOptions{})
}

// ServeStdioWithOptions starts an MCP stdio server whose tools share timeout,
// rate-limit and tracing middleware.
func ServeStdioWithOptions(st *store.Store, projectID int64, options ServerOptions) error {
	return server.ServeStdio(buildServer(st, projectID, options))
}

// buildServer assembles the MCP server: option defaults, instrumented tools and
// resources. It is separate from ServeStdioWithOptions so that startup can be
// tested without attaching to stdio — registration panics (a resource added to a
// server lacking resource capabilities, for one) are otherwise only discovered
// by running the binary.
func buildServer(st *store.Store, projectID int64, options ServerOptions) *server.MCPServer {
	if options.Timeout <= 0 {
		options.Timeout = 30 * time.Second
	}
	if options.RateLimitPerMinute <= 0 {
		options.RateLimitPerMinute = 100
	}
	if options.ContextBudget <= 0 {
		options.ContextBudget = dna.DefaultContextBudget
	}
	if options.Metrics == nil {
		options.Metrics = observability.Default()
	}
	if options.Compression.Language == "" {
		options.Compression.Language = "en"
	}

	s := server.NewMCPServer(
		"phanes-dna",
		"0.1.0",
		// Required before AddResource: mcp-go panics with "Resource
		// capabilities not enabled" otherwise, which crashed `serve` on startup.
		// Args are (subscribe, listChanged): the telepathy bundle is polled on
		// demand, so neither is advertised.
		server.WithResourceCapabilities(false, false),
	)
	handlers := NewDNAHandlersWithOptions(st, projectID, HandlerOptions{ContextBudget: options.ContextBudget, Compression: options.Compression, Metrics: options.Metrics})
	limiter := &rateLimiter{limit: options.RateLimitPerMinute}
	instrument := func(name string, handler toolHandler) toolHandler {
		return instrumentTool(name, handler, limiter, options.Timeout)
	}

	toolDNA := mcp.NewTool("get_project_dna", mcp.WithDescription("Query indexed architecture rules, AST definitions, and design context via local keyword search"), mcp.WithString("query", mcp.Required(), mcp.Description("Architecture query or concept search")), mcp.WithString("conversation_id", mcp.Description("Optional conversation thread ID to update context and retrieve decisions")))
	s.AddTool(toolDNA, instrument("get_project_dna", handlers.HandleGetProjectDNA))
	toolReview := mcp.NewTool("review_architecture", mcp.WithDescription("Inspect project layer dependencies and report architecture violations"), mcp.WithString("conversation_id", mcp.Description("Optional conversation thread ID")))
	s.AddTool(toolReview, instrument("review_architecture", handlers.HandleReviewArchitecture))
	toolSetupRules := mcp.NewTool("setup_project_rules",
		mcp.WithDescription("Write or update PHANES_RULES.md — provide either rules_markdown (string) or choices (JSON string with architecture, language, commits)"),
		mcp.WithString("rules_markdown", mcp.Description("Markdown content conforming to the PHANES_RULES.md structure")),
		mcp.WithString("choices", mcp.Description(`JSON string: {"architecture":"backend-default|clean-hexagonal|free","language":"en|es|free","commits":"conventional|gitmoji|free"}`)))
	s.AddTool(toolSetupRules, instrument("setup_project_rules", handlers.HandleSetupProjectRules))
	toolOnboard := mcp.NewTool("onboard_rules",
		mcp.WithDescription("Detect project state and return structured setup options (architecture presets, language, commits, code health defaults) for the AI agent to walk the user through"))
	s.AddTool(toolOnboard, instrument("onboard_rules", handlers.HandleOnboardRules))
	toolCallers := mcp.NewTool("get_callers",
		mcp.WithDescription("Find what functions or methods call or use a specific symbol"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("The symbol name to find callers for")),
		mcp.WithString("format", mcp.Description("Output format: 'compact' (default) or 'flat'")))
	s.AddTool(toolCallers, instrument("get_callers", handlers.HandleGetCallers))
	toolCallees := mcp.NewTool("get_callees",
		mcp.WithDescription("Find what functions or structs a specific symbol calls or uses"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("The symbol name to find callees for")),
		mcp.WithString("format", mcp.Description("Output format: 'compact' (default) or 'flat'")))
	s.AddTool(toolCallees, instrument("get_callees", handlers.HandleGetCallees))
	toolImpact := mcp.NewTool("get_impact_radius",
		mcp.WithDescription("Trace transitive caller dependencies (blast radius) up to N levels"),
		mcp.WithString("symbol", mcp.Required(), mcp.Description("The symbol name to trace")),
		mcp.WithNumber("levels", mcp.Description("Transitive recursion levels (default 3)")),
		mcp.WithString("format", mcp.Description("Output format: 'compact' (default) or 'flat'")))
	s.AddTool(toolImpact, instrument("get_impact_radius", handlers.HandleGetImpactRadius))
	toolValidate := mcp.NewTool("validate_code", mcp.WithDescription("Proactively validate proposed imports against project dependency constraints and pre-flight compiles the file in a sandbox to prevent ghost package/library hallucinations"), mcp.WithString("file_path", mcp.Required(), mcp.Description("The destination path of the file")), mcp.WithString("content", mcp.Required(), mcp.Description("The proposed source code content")), mcp.WithString("conversation_id", mcp.Description("Optional conversation thread ID")))
	s.AddTool(toolValidate, instrument("validate_code", handlers.HandleValidateCode))
	toolTelepathy := mcp.NewTool("get_context_telepathy", mcp.WithDescription("Get the pre-warmed predictive context bundle for the currently active file in the editor"), mcp.WithString("active_file", mcp.Required(), mcp.Description("The relative file path of the currently active editor file")))
	s.AddTool(toolTelepathy, instrument("get_context_telepathy", handlers.HandleGetContextTelepathy))
	toolRecordDecision := mcp.NewTool("record_architectural_decision", mcp.WithDescription("Record a key architectural decision for this project to persist it in long-term memory across agent sessions"), mcp.WithString("conversation_id", mcp.Required(), mcp.Description("The current conversation or session ID")), mcp.WithString("decision_text", mcp.Required(), mcp.Description("The description of the architectural decision made")), mcp.WithString("tags", mcp.Description("Optional comma-separated tags for the decision")))
	s.AddTool(toolRecordDecision, instrument("record_architectural_decision", handlers.HandleRecordArchitecturalDecision))
	toolCreateCheckpoint := mcp.NewTool("create_checkpoint", mcp.WithDescription("Create a snapshot/checkpoint of the current project state (source files and dependencies) to allow regression tracking"), mcp.WithString("checkpoint_name", mcp.Required(), mcp.Description("The name of the checkpoint")))
	s.AddTool(toolCreateCheckpoint, instrument("create_checkpoint", handlers.HandleCreateCheckpoint))
	toolRestoreCheckpoint := mcp.NewTool("restore_checkpoint", mcp.WithDescription("Restore the project structure and dependency graph from a previously saved checkpoint"), mcp.WithString("checkpoint_name", mcp.Required(), mcp.Description("The name of the checkpoint to restore")))
	s.AddTool(toolRestoreCheckpoint, instrument("restore_checkpoint", handlers.HandleRestoreCheckpoint))
	toolListCheckpoints := mcp.NewTool("list_checkpoints", mcp.WithDescription("List all saved checkpoints/snapshots of the project state"))
	s.AddTool(toolListCheckpoints, instrument("list_checkpoints", handlers.HandleListCheckpoints))
	toolAutofix := mcp.NewTool("autofix_violations", mcp.WithDescription("Generate ready-to-apply patches for architectural or code health violations"), mcp.WithString("scope", mcp.Required(), mcp.Description("Scope of violations to fix: 'staged', 'file:path/to/file.go', or 'violation_ids: [1, 2]'")))
	s.AddTool(toolAutofix, instrument("autofix_violations", handlers.HandleAutofixViolations))

	resTelepathy := mcp.NewResource("telepathy://context", "Latest Predictive Context", mcp.WithMIMEType("text/plain"), mcp.WithResourceDescription("Returns the pre-warmed Caveman bundle of the class/struct most likely to be queried next based on real-time editor mutations"))
	s.AddResource(resTelepathy, handlers.HandleReadTelepathyContext)
	resOverview := mcp.NewResource("project://overview", "Project Overview", mcp.WithMIMEType("text/plain"), mcp.WithResourceDescription("Caveman-compressed project overview covering directory tree, source files, detected technologies, and PHANES_RULES.md"))
	s.AddResource(resOverview, handlers.HandleReadProjectOverview)
	return s
}

func instrumentTool(name string, handler toolHandler, limiter *rateLimiter, timeout time.Duration) toolHandler {
	return func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		if !limiter.allow(time.Now()) {
			return mcp.NewToolResultError("MCP rate limit exceeded; retry in one minute"), nil
		}
		ctx, span := otel.Tracer("github.com/arleyS3/phanes-dna/mcp").Start(ctx, "mcp.tool."+name)
		defer span.End()
		span.SetAttributes(attribute.String("mcp.tool.name", name))
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		result, err := handler(ctx, request)
		if err != nil {
			span.RecordError(err)
			return result, err
		}
		if ctx.Err() == context.DeadlineExceeded {
			span.RecordError(ctx.Err())
			return mcp.NewToolResultError("MCP tool timed out"), nil
		}
		return result, nil
	}
}
