package mcp

import (
	"context"
	"strings"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/mark3labs/mcp-go/mcp"
)

func getResultText(res *mcp.CallToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	if tc, ok := mcp.AsTextContent(res.Content[0]); ok {
		return tc.Text
	}
	return ""
}

func TestHandleGetProjectDNA_EmptyQuery(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	handlers := NewDNAHandlers(st, 1)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_project_dna"
	req.Params.Arguments = map[string]any{}

	res, err := handlers.HandleGetProjectDNA(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !res.IsError {
		t.Errorf("expected error result for empty query, got success")
	}
}

func TestHandleReviewArchitecture_NoViolations(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	handlers := NewDNAHandlers(st, 1)
	req := mcp.CallToolRequest{}
	req.Params.Name = "review_architecture"

	res, err := handlers.HandleReviewArchitecture(context.Background(), req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.IsError {
		t.Errorf("expected clean result, got error")
	}
}

func TestHandleReviewArchitecture_WithViolations(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	_, _ = st.InsertViolation(ctx, &dna.Violation{
		Rule:     "LayerRuleViolation",
		Severity: "error",
		Location: "com/example/service/UserService.java",
		Message:  "Service layer cannot depend directly on Controller layer",
	})

	handlers := NewDNAHandlers(st, 1)
	req := mcp.CallToolRequest{}
	req.Params.Name = "review_architecture"

	res, err := handlers.HandleReviewArchitecture(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if res.IsError {
		t.Errorf("expected non-error result with formatted violations, got error")
	}
}

func TestHandleGetCallers(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "main.go"})

	srcID, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "callerFunc", Line: 10})
	tgtID, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "targetFunc", Line: 20})

	_, _ = st.RawDB().ExecContext(ctx, "INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", srcID, tgtID, "calls")

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_callers"
	req.Params.Arguments = map[string]any{"symbol": "targetFunc"}

	res, err := handlers.HandleGetCallers(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Errorf("unexpected error: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "callerFunc") {
		t.Errorf("expected callerFunc in result, got: %s", text)
	}
}

func TestHandleGetCallees(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "main.go"})

	srcID, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "callerFunc", Line: 10})
	tgtID, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "targetFunc", Line: 20})

	_, _ = st.RawDB().ExecContext(ctx, "INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", srcID, tgtID, "calls")

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_callees"
	req.Params.Arguments = map[string]any{"symbol": "callerFunc"}

	res, err := handlers.HandleGetCallees(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Errorf("unexpected error: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "targetFunc") {
		t.Errorf("expected targetFunc in result, got: %s", text)
	}
}

func TestHandleGetImpactRadius(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "main.go"})

	n1, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "node1", Line: 10})
	n2, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "node2", Line: 20})
	n3, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "node3", Line: 30})

	_, _ = st.RawDB().ExecContext(ctx, "INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", n2, n1, "calls")
	_, _ = st.RawDB().ExecContext(ctx, "INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", n3, n2, "calls")

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_impact_radius"
	req.Params.Arguments = map[string]any{"symbol": "node1", "levels": float64(2)}

	res, err := handlers.HandleGetImpactRadius(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Errorf("unexpected error: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "node2") || !strings.Contains(text, "node3") {
		t.Errorf("expected node2 and node3 in transitive impact, got: %s", text)
	}
}

func TestHandleGetProjectDNA_KeywordSearch(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "main.go"})

	_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
		StartLine: 1,
		Content:   "JWT Authentication token handler",
	})

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_project_dna"
	req.Params.Arguments = map[string]any{"query": "JWT Authentication"}

	res, err := handlers.HandleGetProjectDNA(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Errorf("unexpected error: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "JWT Authentication token handler") {
		t.Errorf("expected chunk content in search results, got: %s", text)
	}
}
