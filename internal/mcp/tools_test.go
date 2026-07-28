package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

func TestHandleGetProjectDNA_RespectsTokenBudget(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "60")

	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "app/Order.java"})

	// Insert enough cards to blow past a 60-token budget.
	for i := 0; i < 20; i++ {
		card := dna.SymbolCard{
			File: "app/order/OrderService.java", Layer: "service",
			Kind: "class", Name: fmt.Sprintf("OrderService%d", i), Line: i * 10,
			Annotations: []string{"Service"},
			Members: []dna.Member{
				{Kind: "field", Name: "repo", Type: "OrderRepository", Annotations: []string{"Autowired"}, Line: 1},
				{Kind: "method", Name: "saveOrder", Params: "Order", Returns: "Order", Line: 2},
			},
		}
		_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
			StartLine: i,
			Content:   dna.PackCards([]dna.SymbolCard{card}),
		})
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_project_dna"
	req.Params.Arguments = map[string]any{"query": "OrderService"}

	res, err := handlers.HandleGetProjectDNA(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	if got := dna.EstimateTokens(text); got > 60 {
		t.Fatalf("response exceeded configured budget: %d tokens\n---\n%s", got, text)
	}
	if !strings.Contains(text, "budget=60") {
		t.Fatalf("response must disclose the budget applied, got: %s", text)
	}
}

func TestHandleGetProjectDNA_InvalidBudgetFallsBackToDefault(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "abc")

	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "app/Order.java"})
	_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{StartLine: 0, Content: "C:OrderService"})

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_project_dna"
	req.Params.Arguments = map[string]any{"query": "OrderService"}

	res, err := handlers.HandleGetProjectDNA(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	if !strings.Contains(text, fmt.Sprintf("budget=%d", dna.DefaultContextBudget)) {
		t.Fatalf("invalid budget must fall back to the %d default, got: %s", dna.DefaultContextBudget, text)
	}
	if !strings.Contains(text, "C:OrderService") {
		t.Fatalf("expected card content in response, got: %s", text)
	}
}

func TestHandleGetProjectDNA_DedupesFileHeadersAndKeepsWholeCards(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "300")

	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "app/order/OrderService.java"})

	// 12 cards from the SAME file: each chunk carries its own F: header.
	for i := 0; i < 12; i++ {
		card := dna.SymbolCard{
			File: "app/order/OrderService.java", Layer: "service",
			Kind: "class", Name: fmt.Sprintf("OrderService%d", i), Line: i * 10,
			Members: []dna.Member{
				{Kind: "method", Name: "saveOrder", Params: "Order", Returns: "Order", Line: 1},
			},
		}
		_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
			StartLine: i,
			Content:   dna.PackCards([]dna.SymbolCard{card}),
		})
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_project_dna"
	req.Params.Arguments = map[string]any{"query": "OrderService"}

	res, err := handlers.HandleGetProjectDNA(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	text := getResultText(res)

	if n := strings.Count(text, "F:app/order/OrderService.java|service"); n != 1 {
		t.Errorf("file header must appear once, got %d\n---\n%s", n, text)
	}
	if !strings.Contains(text, " m:saveOrder(Order):Order") {
		t.Errorf("expected whole cards with signatures, got:\n%s", text)
	}
	if strings.Contains(text, "detail=names-only") {
		t.Errorf("must not degrade to names-only when whole cards fit:\n%s", text)
	}
	if got := dna.EstimateTokens(text); got > 300 {
		t.Errorf("response exceeded budget: %d tokens", got)
	}
}

func TestHandleValidateCode(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-mcp-val-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	pomContent := `
<project>
    <parent>
        <groupId>org.springframework.boot</groupId>
        <artifactId>spring-boot-starter-parent</artifactId>
        <version>3.0.5</version>
    </parent>
</project>`
	_ = os.WriteFile(filepath.Join(tmpDir, "pom.xml"), []byte(pomContent), 0644)

	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: tmpDir})

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "validate_code"
	req.Params.Arguments = map[string]any{
		"file_path": "src/main/java/com/example/service/UserService.java",
		"content":   "import javax.persistence.Entity;\npublic class UserService {}",
	}

	res, err := handlers.HandleValidateCode(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Errorf("unexpected error result: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "jakarta.persistence") {
		t.Errorf("expected validation failure recommending jakarta, got: %s", text)
	}
}

// TestHandleReviewArchitecture_CombinedCodeHealthAndArchitectureViolations
// covers the code-health-audit spec's "Combined violation output" scenario:
// a project with both a layer-rule violation and a God Object file must
// surface both violation types through a single review_architecture call,
// with no separate tool call required.
func TestHandleReviewArchitecture_CombinedCodeHealthAndArchitectureViolations(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-mcp-health-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "combined-test", RootPath: tmpDir})
	if err != nil {
		t.Fatalf("InsertProject: %v", err)
	}

	// A real, forbidden layer dependency: GetViolations wipes the
	// violations table on every call and regenerates it from AuditArchitecture,
	// AuditNamingConventions, AuditNoEmojisInComments, and AuditCodeHealth —
	// so the architecture violation must come from actual layer_rules +
	// mismatched imports, not a direct manual INSERT (which would be wiped).
	if _, err := st.RawDB().ExecContext(ctx,
		"INSERT INTO layer_rules(src_layer, tgt_layer, allowed, severity) VALUES(?, ?, ?, ?)",
		"controller", "domain", 0, "error"); err != nil {
		t.Fatalf("insert layer_rule: %v", err)
	}

	controllerFile := "pkg/controller/handler.go"
	fullControllerFile := filepath.Join(tmpDir, controllerFile)
	if err := os.MkdirAll(filepath.Dir(fullControllerFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullControllerFile, []byte("package controller\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	controllerFileID, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: controllerFile, Layers: []string{"controller"}})
	if err != nil {
		t.Fatalf("InsertSourceFile(controller): %v", err)
	}
	if _, err := st.InsertASTNode(ctx, controllerFileID, nil, &dna.ASTNode{Type: "import", Name: "pkg/domain", Line: 3}); err != nil {
		t.Fatalf("InsertASTNode(import): %v", err)
	}

	domainFile := "pkg/domain/service.go"
	fullDomainFile := filepath.Join(tmpDir, domainFile)
	if err := os.MkdirAll(filepath.Dir(fullDomainFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullDomainFile, []byte("package domain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: domainFile, Layers: []string{"domain"}}); err != nil {
		t.Fatalf("InsertSourceFile(domain): %v", err)
	}

	// A God Object file: 25 indexed methods > default max_functions_per_file (20).
	godFile := "pkg/god.go"
	fullGodFile := filepath.Join(tmpDir, godFile)
	if err := os.MkdirAll(filepath.Dir(fullGodFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullGodFile, []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fileID, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: godFile, Layers: []string{"domain"}})
	if err != nil {
		t.Fatalf("InsertSourceFile: %v", err)
	}
	for i := 0; i < 25; i++ {
		if _, err := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "method", Name: "M" + string(rune('A'+i)), Line: 1 + i}); err != nil {
			t.Fatalf("InsertASTNode: %v", err)
		}
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "review_architecture"

	res, err := handlers.HandleReviewArchitecture(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected non-error result, got error: %s", getResultText(res))
	}

	text := getResultText(res)
	if !strings.Contains(text, "controller-imports-domain") {
		t.Errorf("expected real architecture violation (controller-imports-domain) in combined output, got: %s", text)
	}
	if !strings.Contains(text, "code-health-god-object") {
		t.Errorf("expected code-health-god-object violation in combined output, got: %s", text)
	}

	var resultViolations []*dna.Violation
	if err := json.Unmarshal([]byte(text), &resultViolations); err != nil {
		t.Fatalf("expected JSON response, got error: %v, raw text: %q", err, text)
	}

	foundGodObject := false
	for _, v := range resultViolations {
		if v.Rule == "code-health-god-object" {
			foundGodObject = true
			if v.Limit != 20 {
				t.Errorf("expected limit 20 for god object, got %d", v.Limit)
			}
			if v.Actual != 25 {
				t.Errorf("expected actual 25 for god object, got %d", v.Actual)
			}
			if v.SuggestedFix != "split_file" {
				t.Errorf("expected suggested_fix split_file, got %q", v.SuggestedFix)
			}
		}
	}
	if !foundGodObject {
		t.Errorf("expected god object violation in JSON array")
	}
}

func TestHandleGetCallersCompactFormat_DefaultOutput(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "800")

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
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	if !strings.Contains(text, "[PHANES CONTEXT]") {
		t.Errorf("expected [PHANES CONTEXT] header in compact output, got:\n%s", text)
	}
	if !strings.Contains(text, "callerFunc") {
		t.Errorf("expected callerFunc in output, got:\n%s", text)
	}
}

func TestHandleGetCallersCompactFormat_FlatFallback(t *testing.T) {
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
	req.Params.Arguments = map[string]any{"symbol": "targetFunc", "format": "flat"}

	res, err := handlers.HandleGetCallers(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	// Flat format: just the plain "- name (path)" lines, NO [PHANES CONTEXT] header
	if strings.Contains(text, "[PHANES CONTEXT]") {
		t.Errorf("flat format must NOT have [PHANES CONTEXT] header, got:\n%s", text)
	}
	if !strings.Contains(text, "- callerFunc (main.go)") {
		t.Errorf("expected flat format '- callerFunc (main.go)', got:\n%s", text)
	}
}

func TestHandleGetCalleesCompactFormat_DefaultOutput(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "800")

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
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	if !strings.Contains(text, "[PHANES CONTEXT]") {
		t.Errorf("expected [PHANES CONTEXT] header, got:\n%s", text)
	}
	if !strings.Contains(text, "targetFunc") {
		t.Errorf("expected targetFunc in output, got:\n%s", text)
	}
}

func TestHandleGetImpactRadiusCompactFormat_DefaultOutput(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "800")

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

	_, _ = st.RawDB().ExecContext(ctx, "INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", n2, n1, "calls")

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_impact_radius"
	req.Params.Arguments = map[string]any{"symbol": "node1", "levels": float64(2)}

	res, err := handlers.HandleGetImpactRadius(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	if !strings.Contains(text, "[PHANES CONTEXT]") {
		t.Errorf("expected [PHANES CONTEXT] header, got:\n%s", text)
	}
	if !strings.Contains(text, "L1") {
		t.Errorf("expected Level prefix L1 in impact radius output, got:\n%s", text)
	}
	if !strings.Contains(text, "node2") {
		t.Errorf("expected node2 in output, got:\n%s", text)
	}
}

func TestHandleGetCallersCompact_BudgetTruncation(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "30")

	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "main.go"})

	// Insert multiple callers to generate enough text to exceed a tiny budget.
	for _, name := range []string{"callerA", "callerB", "callerC"} {
		srcID, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: name, Line: 10})
		tgtID, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "targetFunc", Line: 20})
		_, _ = st.RawDB().ExecContext(ctx, "INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", srcID, tgtID, "calls")
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "get_callers"
	req.Params.Arguments = map[string]any{"symbol": "targetFunc"}

	res, err := handlers.HandleGetCallers(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("unexpected error: %s", getResultText(res))
	}

	text := getResultText(res)
	// The budget is small enough to cause truncation.
	// We verify by checking EstimateTokens stays within budget.
	if got := dna.EstimateTokens(text); got > 30 {
		t.Fatalf("response exceeded configured budget: %d tokens\n---\n%s", got, text)
	}
	if !strings.Contains(text, "budget=30") {
		t.Errorf("response must disclose the budget, got:\n%s", text)
	}
	if !strings.Contains(text, "…") {
		t.Errorf("expected truncation marker in budget-limited output, got:\n%s", text)
	}
}

func TestHandleGetContextTelepathy(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test-proj", RootPath: "/tmp/test"})

	handlers := NewDNAHandlers(st, projID)

	// Set up a mock predicted bundle in database
	err = st.SavePredictedBundle(ctx, projID, "src/UserController.java", "F:src/UserController.java\nC:UserController")
	if err != nil {
		t.Fatalf("SavePredictedBundle failed: %v", err)
	}

	req := mcp.CallToolRequest{}
	req.Params.Name = "get_context_telepathy"
	req.Params.Arguments = map[string]any{"active_file": "src/UserController.java"}

	res, err := handlers.HandleGetContextTelepathy(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.IsError {
		t.Fatalf("expected success, got error: %s", getResultText(res))
	}

	text := getResultText(res)
	if !strings.Contains(text, "UserController") {
		t.Errorf("expected UserController in bundle, got: %s", text)
	}
}

func TestHandleReadTelepathyContext(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test-proj", RootPath: "/tmp/test"})

	handlers := NewDNAHandlers(st, projID)

	// Verify initial empty read state
	req := mcp.ReadResourceRequest{}
	req.Params.URI = "telepathy://context"

	res, err := handlers.HandleReadTelepathyContext(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) == 0 {
		t.Fatalf("expected resource content response")
	}
	tc, ok := res[0].(mcp.TextResourceContents)
	if !ok {
		t.Fatalf("expected TextResourceContents, got %T", res[0])
	}
	if !strings.Contains(tc.Text, "No telepathy context") {
		t.Errorf("expected placeholder text, got: %s", tc.Text)
	}

	// Set up a predicted bundle
	err = st.SavePredictedBundle(ctx, projID, "src/OrderController.java", "F:src/OrderController.java\nC:OrderController")
	if err != nil {
		t.Fatalf("SavePredictedBundle failed: %v", err)
	}

	res, err = handlers.HandleReadTelepathyContext(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	tc = res[0].(mcp.TextResourceContents)
	if !strings.Contains(tc.Text, "OrderController") {
		t.Errorf("expected OrderController in bundle, got: %s", tc.Text)
	}
}

func TestHandleReadProjectOverview_NormalProject(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-overview-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	// go.mod for technology detection
	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte("module test\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// PHANES_RULES.md
	rulesContent := "# Architecture Rules\n\nServices must not depend on controllers\nComments in English\n"
	if err := os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), []byte(rulesContent), 0o644); err != nil {
		t.Fatal(err)
	}

	// Source files on disk + in DB
	if err := os.MkdirAll(filepath.Join(tmpDir, "cmd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "cmd", "main.go"), []byte("package main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "internal", "mcp"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "internal", "mcp", "tools.go"), []byte("package mcp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(tmpDir, "internal", "dna"), 0o755); err != nil {
		t.Fatal(err)
	}

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "test-proj", RootPath: tmpDir})
	if err != nil {
		t.Fatalf("InsertProject: %v", err)
	}

	for _, p := range []string{"cmd/main.go", "internal/mcp/tools.go", "internal/dna/model.go"} {
		if _, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: p}); err != nil {
			t.Fatalf("InsertSourceFile(%s): %v", p, err)
		}
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.ReadResourceRequest{}
	req.Params.URI = "project://overview"

	res, err := handlers.HandleReadProjectOverview(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) == 0 {
		t.Fatalf("expected resource content response")
	}
	tc, ok := res[0].(mcp.TextResourceContents)
	if !ok {
		t.Fatalf("expected TextResourceContents, got %T", res[0])
	}
	text := tc.Text
	if text == "" {
		t.Fatal("overview must not be empty")
	}
	if !strings.HasPrefix(text, "[PHANES CONTEXT]") {
		t.Errorf("expected [PHANES CONTEXT] header prefix")
	}
	if !strings.Contains(text, "budget=") {
		t.Errorf("expected budget= in header")
	}
	if !strings.Contains(text, "Go") {
		t.Errorf("expected Go technology detection, got:\n%s", text)
	}
	if !strings.Contains(text, "Architecture Rules") && !strings.Contains(text, "architecture rules") {
		t.Errorf("expected PHANES_RULES.md content in overview, got:\n%s", text)
	}
}

func TestHandleReadProjectOverview_EmptyProject(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-overview-empty-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	// No go.mod, no PHANES_RULES.md, no source files in DB
	projID, err := st.InsertProject(ctx, &dna.Project{Name: "empty-proj", RootPath: tmpDir})
	if err != nil {
		t.Fatalf("InsertProject: %v", err)
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.ReadResourceRequest{}
	req.Params.URI = "project://overview"

	res, err := handlers.HandleReadProjectOverview(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) == 0 {
		t.Fatalf("expected resource content response")
	}
	tc, ok := res[0].(mcp.TextResourceContents)
	if !ok {
		t.Fatalf("expected TextResourceContents, got %T", res[0])
	}
	text := tc.Text
	if text == "" {
		t.Fatal("overview must not be empty even for empty project")
	}
	if !strings.HasPrefix(text, "[PHANES CONTEXT]") {
		t.Errorf("expected [PHANES CONTEXT] header prefix")
	}
}

func TestHandleReadProjectOverview_BudgetTruncation(t *testing.T) {
	t.Setenv("PHANES_CONTEXT_BUDGET", "40")

	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-overview-budget-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	// Many source files to blow past tiny budget
	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte("module test\n\ngo 1.25\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "budget-proj", RootPath: tmpDir})
	if err != nil {
		t.Fatalf("InsertProject: %v", err)
	}

	for i := 0; i < 50; i++ {
		p := fmt.Sprintf("src/file%d.go", i)
		if _, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: p}); err != nil {
			t.Fatalf("InsertSourceFile: %v", err)
		}
	}

	handlers := NewDNAHandlers(st, projID)
	req := mcp.ReadResourceRequest{}
	req.Params.URI = "project://overview"

	res, err := handlers.HandleReadProjectOverview(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(res) == 0 {
		t.Fatalf("expected resource content response")
	}
	tc, ok := res[0].(mcp.TextResourceContents)
	if !ok {
		t.Fatalf("expected TextResourceContents, got %T", res[0])
	}
	text := tc.Text
	if got := dna.EstimateTokens(text); got > 40 {
		t.Fatalf("response exceeded configured budget: %d tokens\n---\n%s", got, text)
	}
	if !strings.Contains(text, "budget=40") {
		t.Errorf("response must disclose budget=40, got:\n%s", text)
	}
	if !strings.Contains(text, "true") {
		t.Errorf("expected truncated=true in header for budget-limited output, got:\n%s", text)
	}
}
