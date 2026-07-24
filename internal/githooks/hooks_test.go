package githooks

import (
	"os"
	"path/filepath"
	"testing"
)

// --- Task 2.7 / 3.1 / 4.6: checkScopeVsLayer + ValidateCommitMessageFromFile scope-vs-layer cross-check ---

func TestCheckScopeVsLayer(t *testing.T) {
	tests := []struct {
		name        string
		scope       string
		ctx         *ScopeLayerContext
		wantWarning string
		wantErr     bool
	}{
		{
			name:        "nil context skips silently",
			scope:       "store",
			ctx:         nil,
			wantWarning: "",
			wantErr:     false,
		},
		{
			name:  "scope matches changed files' layer",
			scope: "store",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/store/sqlite.go"},
				FileLayers:   map[string]string{"internal/store/sqlite.go": "store"},
			},
			wantWarning: "",
			wantErr:     false,
		},
		{
			name:  "scope mismatches changed files' layer",
			scope: "store",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/mcp/tools.go"},
				FileLayers:   map[string]string{"internal/mcp/tools.go": "mcp"},
			},
			wantWarning: "mcp",
			wantErr:     false,
		},
		{
			name:  "diff spans multiple layers, scope matches one of them",
			scope: "store",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/store/sqlite.go", "internal/mcp/tools.go"},
				FileLayers: map[string]string{
					"internal/store/sqlite.go": "store",
					"internal/mcp/tools.go":    "mcp",
				},
			},
			wantWarning: "",
			wantErr:     false,
		},
		{
			name:  "diff spans multiple layers, scope matches none",
			scope: "githooks",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/store/sqlite.go", "internal/mcp/tools.go"},
				FileLayers: map[string]string{
					"internal/store/sqlite.go": "store",
					"internal/mcp/tools.go":    "mcp",
				},
			},
			wantWarning: "store",
			wantErr:     false,
		},
		{
			name:  "no layer info resolved for changed files skips silently",
			scope: "store",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/store/sqlite.go"},
				FileLayers:   map[string]string{},
			},
			wantWarning: "",
			wantErr:     false,
		},
		{
			name:  "no scope declared skips the cross-check",
			scope: "",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/mcp/tools.go"},
				FileLayers:   map[string]string{"internal/mcp/tools.go": "mcp"},
			},
			wantWarning: "",
			wantErr:     false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			warning, err := checkScopeVsLayer(tc.scope, tc.ctx)
			if (err != nil) != tc.wantErr {
				t.Fatalf("checkScopeVsLayer() error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantWarning == "" {
				if warning != "" {
					t.Errorf("checkScopeVsLayer() warning = %q, want empty", warning)
				}
				return
			}
			if warning == "" {
				t.Errorf("checkScopeVsLayer() warning = empty, want it to mention %q", tc.wantWarning)
				return
			}
			if !containsSubstr(warning, tc.scope) || !containsSubstr(warning, tc.wantWarning) {
				t.Errorf("checkScopeVsLayer() warning = %q, want it to mention scope %q and layer %q", warning, tc.scope, tc.wantWarning)
			}
		})
	}
}

func containsSubstr(s, substr string) bool {
	return len(s) >= len(substr) && (substr == "" || indexOf(s, substr) != -1)
}

func indexOf(s, substr string) int {
	for i := 0; i+len(substr) <= len(s); i++ {
		if s[i:i+len(substr)] == substr {
			return i
		}
	}
	return -1
}

// --- Task 3.1 / 4.6: ValidateCommitMessageFromFile wiring the cross-check as a non-blocking warning ---

func writeTempCommitMsg(t *testing.T, msg string) string {
	t.Helper()
	f, err := os.CreateTemp("", "phanes-commit-msg-*")
	if err != nil {
		t.Fatalf("create temp commit msg file: %v", err)
	}
	if _, err := f.WriteString(msg); err != nil {
		t.Fatalf("write temp commit msg file: %v", err)
	}
	f.Close()
	t.Cleanup(func() { os.Remove(f.Name()) })
	return f.Name()
}

func writeTempRules(t *testing.T, markdown string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "PHANES_RULES.md")
	if err := os.WriteFile(path, []byte(markdown), 0o644); err != nil {
		t.Fatalf("write temp rules file: %v", err)
	}
	return path
}

func TestValidateCommitMessageFromFile_ScopeVsLayer(t *testing.T) {
	rulesMd := "# Rules\n\n## 3. Git Conventions (LLM Evaluated)\n" +
		"- Commit messages must follow Conventional Commits specification.\n"

	tests := []struct {
		name    string
		msg     string
		ctx     *ScopeLayerContext
		wantErr bool
	}{
		{
			name:    "nil layer context never blocks and skips cross-check",
			msg:     "fix(store): correct nil check",
			ctx:     nil,
			wantErr: false,
		},
		{
			name: "matching scope never blocks",
			msg:  "fix(store): correct nil check",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/store/sqlite.go"},
				FileLayers:   map[string]string{"internal/store/sqlite.go": "store"},
			},
			wantErr: false,
		},
		{
			name: "mismatched scope warns but never blocks",
			msg:  "fix(store): correct nil check",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/mcp/tools.go"},
				FileLayers:   map[string]string{"internal/mcp/tools.go": "mcp"},
			},
			wantErr: false,
		},
		{
			name: "multi-layer diff with no matching scope warns but never blocks",
			msg:  "fix(githooks): correct nil check",
			ctx: &ScopeLayerContext{
				ChangedFiles: []string{"internal/store/sqlite.go", "internal/mcp/tools.go"},
				FileLayers: map[string]string{
					"internal/store/sqlite.go": "store",
					"internal/mcp/tools.go":    "mcp",
				},
			},
			wantErr: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			msgFile := writeTempCommitMsg(t, tc.msg)
			rulesFile := writeTempRules(t, rulesMd)

			err := ValidateCommitMessageFromFile(msgFile, rulesFile, tc.ctx)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateCommitMessageFromFile() error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestInstallAndUninstallHooks(t *testing.T) {
	tmpDir := t.TempDir()
	gitDir := filepath.Join(tmpDir, ".git")
	if err := os.MkdirAll(gitDir, 0755); err != nil {
		t.Fatalf("failed to create temp .git dir: %v", err)
	}

	// Install
	if err := InstallHooks(tmpDir, "all"); err != nil {
		t.Fatalf("InstallHooks failed: %v", err)
	}

	preCommit := filepath.Join(gitDir, "hooks", "pre-commit")
	if _, err := os.Stat(preCommit); os.IsNotExist(err) {
		t.Errorf("expected pre-commit hook file at %s", preCommit)
	}

	prePush := filepath.Join(gitDir, "hooks", "pre-push")
	if _, err := os.Stat(prePush); os.IsNotExist(err) {
		t.Errorf("expected pre-push hook file at %s", prePush)
	}

	// Uninstall
	if err := UninstallHooks(tmpDir); err != nil {
		t.Fatalf("UninstallHooks failed: %v", err)
	}

	if _, err := os.Stat(preCommit); !os.IsNotExist(err) {
		t.Errorf("expected pre-commit hook to be removed")
	}
}
