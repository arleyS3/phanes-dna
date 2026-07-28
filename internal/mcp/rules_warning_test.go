package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
)

// newQueryRequest builds a get_project_dna call for the given query.
func newQueryRequest(query string) mcp.CallToolRequest {
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_project_dna"
	req.Params.Arguments = map[string]any{"query": query}
	return req
}

// resultText flattens a tool result's text content.
func resultText(t *testing.T, result *mcp.CallToolResult) string {
	t.Helper()
	if result == nil {
		t.Fatal("nil tool result")
	}
	var out strings.Builder
	for _, content := range result.Content {
		if text, ok := content.(mcp.TextContent); ok {
			out.WriteString(text.Text)
		}
	}
	return out.String()
}

// The rules-missing warning must describe the project the handler is serving.
//
// It used to read projects[0].RootPath, so with more than one project in the
// database the warning reflected an arbitrary other project. Found while
// verifying the MCP server: a stray project row (created by `analyze --help`,
// which took the flag as a path) sorted first, so the agent was told
// PHANES_RULES.md was missing while the file existed. That is actively harmful —
// it invites the agent to overwrite existing project rules.
func TestGetProjectDNADoesNotWarnWhenRulesExistForTheServedProject(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()

	// A stray project that sorts first and has no rules file on disk.
	strayRoot := filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := st.InsertProject(ctx, &dna.Project{Name: "--help", RootPath: strayRoot}); err != nil {
		t.Fatalf("insert stray project: %v", err)
	}

	// The real project, which DOES have PHANES_RULES.md.
	realRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(realRoot, "PHANES_RULES.md"), []byte("# Rules\n"), 0o644); err != nil {
		t.Fatalf("write rules file: %v", err)
	}
	realID, err := st.InsertProject(ctx, &dna.Project{Name: "real", RootPath: realRoot})
	if err != nil {
		t.Fatalf("insert real project: %v", err)
	}

	handlers := NewDNAHandlersWithOptions(st, realID, HandlerOptions{})
	result, err := handlers.HandleGetProjectDNA(ctx, newQueryRequest("anything"))
	if err != nil {
		t.Fatalf("HandleGetProjectDNA: %v", err)
	}

	if strings.Contains(resultText(t, result), "PHANES_RULES.md missing") {
		t.Errorf("warned that rules are missing, but the served project has them at %s\noutput:\n%s",
			realRoot, resultText(t, result))
	}
}

// The inverse: when the served project genuinely lacks a rules file, the warning
// must still appear even if another project has one.
func TestGetProjectDNAWarnsWhenTheServedProjectLacksRules(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()

	// A project WITH rules that sorts first.
	withRules := t.TempDir()
	if err := os.WriteFile(filepath.Join(withRules, "PHANES_RULES.md"), []byte("# Rules\n"), 0o644); err != nil {
		t.Fatalf("write rules file: %v", err)
	}
	if _, err := st.InsertProject(ctx, &dna.Project{Name: "other", RootPath: withRules}); err != nil {
		t.Fatalf("insert first project: %v", err)
	}

	// The served project has none.
	bareID, err := st.InsertProject(ctx, &dna.Project{Name: "bare", RootPath: t.TempDir()})
	if err != nil {
		t.Fatalf("insert served project: %v", err)
	}

	handlers := NewDNAHandlersWithOptions(st, bareID, HandlerOptions{})
	result, err := handlers.HandleGetProjectDNA(ctx, newQueryRequest("anything"))
	if err != nil {
		t.Fatalf("HandleGetProjectDNA: %v", err)
	}

	if !strings.Contains(resultText(t, result), "PHANES_RULES.md missing") {
		t.Errorf("the served project has no rules file but no warning was emitted\noutput:\n%s",
			resultText(t, result))
	}
}
