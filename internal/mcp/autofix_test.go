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

func TestHandleAutofixViolations(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create memory store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-mcp-autofix-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "autofix-test", RootPath: tmpDir})
	setupAutofixTestEnv(t, tmpDir, st, projID)

	handlers := NewDNAHandlers(st, projID)
	req := mcp.CallToolRequest{}
	req.Params.Name = "autofix_violations"
	req.Params.Arguments = map[string]any{"scope": "file:pkg/long.go"}

	res, err := handlers.HandleAutofixViolations(ctx, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	assertAutofixResult(t, res)
}

func setupAutofixTestEnv(t *testing.T, tmpDir string, st *store.Store, projID int64) {
	t.Helper()
	ctx := context.Background()
	filePath := "pkg/long.go"
	fullPath := filepath.Join(tmpDir, filePath)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatal(err)
	}

	code := "package pkg\n\nfunc LongFunction() {\n\t// comment 1\n\t// comment 2\n\t// parse flags\n\t{\n\t\tprintln(1)\n\t\tprintln(2)\n\t\tprintln(3)\n\t\tprintln(4)\n\t\tprintln(5)\n\t}\n}\n"
	if err := os.WriteFile(fullPath, []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}

	rulesMd := "## 4. Code Health Thresholds\n- max_function_lines: `5`\n"
	if err := os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), []byte(rulesMd), 0o644); err != nil {
		t.Fatal(err)
	}

	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: filePath, Layers: []string{"domain"}})
	_, _ = st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "function", Name: "LongFunction", Line: 3})
}

func assertAutofixResult(t *testing.T, res *mcp.CallToolResult) {
	t.Helper()
	if res.IsError {
		t.Fatalf("expected success, got error: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "parseFlags") {
		t.Errorf("expected extract candidate name 'parseFlags' in patch, got: %s", text)
	}
	if !strings.Contains(text, "--- a/pkg/long.go") {
		t.Errorf("expected diff header in patch, got: %s", text)
	}
}
