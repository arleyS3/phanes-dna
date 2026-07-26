package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad_AppliesYAMLAndEnvironmentOverrides(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".phanes"), 0o755); err != nil {
		t.Fatal(err)
	}
	content := `
analysis:
  exclude_patterns: ["*_test.go", "vendor/"]
  parallel_workers: 4
rules:
  strict_mode: true
  language: es
  technical_terms: [MCP]
mcp:
  rate_limit: 25/min
  timeout: 5s
context:
  budget: 321
storage:
  database_path: configured.db
observability:
  listen_addr: 127.0.0.1:9090
`
	if err := os.WriteFile(filepath.Join(root, DefaultConfigPath), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PHANES_DB_PATH", "environment.db")
	t.Setenv("PHANES_CONTEXT_BUDGET", "654")
	cfg, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Storage.DatabasePath != "environment.db" || cfg.Context.Budget != 654 {
		t.Fatalf("environment must override YAML: %#v", cfg)
	}
	if cfg.Analysis.ParallelWorkers != 4 || !cfg.IsExcluded("vendor/pkg/file.go") || !cfg.IsExcluded("foo_test.go") {
		t.Fatalf("analysis configuration was not applied: %#v", cfg.Analysis)
	}
	if limit, _ := cfg.RateLimitPerMinute(); limit != 25 {
		t.Fatalf("expected rate limit 25, got %d", limit)
	}
}

func TestLoad_RejectsInvalidRateLimit(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".phanes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, DefaultConfigPath), []byte("mcp:\n  rate_limit: fast\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root); err == nil {
		t.Fatal("expected invalid rate limit error")
	}
}
