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

func TestHandleValidateCode_CodeHealthPreFlight(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tmpDir, err := os.MkdirTemp("", "phanes-mcp-val-health-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	setupPreflightTestEnv(t, tmpDir)

	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test-val-health", RootPath: tmpDir})
	handlers := NewDNAHandlers(st, projID)

	req := mcp.CallToolRequest{}
	req.Params.Name = "validate_code"
	req.Params.Arguments = map[string]any{
		"file_path": "pkg/long.go",
		"content":   getPreflightViolatingContent(),
	}

	res, err := handlers.HandleValidateCode(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	assertPreflightResult(t, res)
}

func setupPreflightTestEnv(t *testing.T, tmpDir string) {
	t.Helper()
	rulesMd := "## 4. Code Health Thresholds\n- max_function_lines: `5`\n"
	if err := os.WriteFile(filepath.Join(tmpDir, "PHANES_RULES.md"), []byte(rulesMd), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "go.mod"), []byte("module pkg\ngo 1.20\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func getPreflightViolatingContent() string {
	return `package pkg

func VeryLongFunction() {
	println(1)
	println(2)
	println(3)
	println(4)
	println(5)
	println(6)
	println(7)
	println(8)
}
`
}

func assertPreflightResult(t *testing.T, res *mcp.CallToolResult) {
	t.Helper()
	if res.IsError {
		t.Errorf("unexpected error result: %s", getResultText(res))
	}
	text := getResultText(res)
	if !strings.Contains(text, "[PHANES CODE HEALTH VIOLATIONS DETECTED]") {
		t.Errorf("expected code health violations block, got: %s", text)
	}
	if !strings.Contains(text, "code-health-long-function") {
		t.Errorf("expected code-health-long-function violation, got: %s", text)
	}
}
