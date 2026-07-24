# Design: Code Health Audit (Spaghetti-Code Detection)

## Technical Approach

Add `AuditCodeHealth(ctx, projectID) error` in a new `internal/store/health.go`, mirroring `AuditArchitecture`/`AuditNamingConventions`: query `source_files` (id, rel_path, layer) for the project, query `ast_nodes` (`node_type IN ('function','method')` ordered by `start_line`) per file, evaluate four smells, `INSERT INTO violations`. `HandleReviewArchitecture` already reads via `GetViolations`, so wiring is one added audit call before review responds — no new MCP tool, no new schema.

Confirmed by reading `analyzer/golang.go`, `analyzer/generic.go`, `analyzer/java.go`, `migrations.go`: `ast_nodes` stores only `node_type`, `name`, `start_line` — no `end_line`, no params, no nesting metadata. So:
- **Function length** / **God Object**: derivable purely from stored data (start-line deltas, per-file counts).
- **Nesting depth** / **param count**: not stored; computed by re-reading the source file on disk at audit time via a bounded brace/paren scan — in-memory only, no schema change. If the file is unreadable, skip that node's nesting/param check silently (spec's "nesting data unavailable" scenario).

## Architecture Decisions

| Decision | Choice | Alternatives considered | Rationale |
|----------|--------|--------------------------|-----------|
| Function length | Sort a file's function/method nodes by `start_line`; span = next node's `start_line` − this node's `start_line` (last function's span = file line count − its `start_line`) | Add `end_line` column; re-parse full AST for ranges | Zero schema change; reuses indexed ordering; adequate sibling-boundary approximation for a >50-line threshold |
| Nesting depth & params | `computeNestingAndParams(filePath string, startLine int) (depth, params int, err error)`: seek to `startLine`, scan brace depth to balanced-zero, count top-level comma-separated params in first `(...)` after the name, excluding a Go receiver `(r *T)` | Add nesting/param columns to `ast_nodes`; skip nesting/params entirely | Keeps schema untouched; cost is O(function body), acceptable for review-time, not a hot path; spec requires both checks |
| Scope-vs-layer source | `checkScopeVsLayer` queries `SELECT rel_path, layer FROM source_files WHERE project_id=? AND rel_path IN (...)` — reuses layer values `AuditArchitecture` already persists | Duplicate a path-prefix heuristic inside `hooks.go` | Single source of truth; avoids the duplication risk flagged in the proposal; `hooks.go` has no DB access today so this requires passing store/projectID into the hook path |

## Data Flow

    review_architecture (MCP)
         │
         ▼
    HandleReviewArchitecture ──▶ Store.GetViolations
         ▲ (writes rows before read)
    Store.AuditArchitecture ──┐
    Store.AuditNamingConventions ──┼──▶ violations table
    Store.AuditNoEmojisInComments ──┘
    Store.AuditCodeHealth (NEW) ────┘
         │ reads
         ▼
    ast_nodes + source_files (per project_id)

    commit-msg hook ──▶ ValidateCommitMessageFromFile
         │ (optional, if store reachable)
         ▼
    store.GetFileLayers(changed files) ──▶ warn if scope ∉ {layers}

## File Changes

| File | Action | Description |
|------|--------|-------------|
| `internal/store/health.go` | Create | `AuditCodeHealth`, `computeNestingAndParams`, threshold loader, `GetFileLayers` |
| `internal/store/health_test.go` | Create | Table-driven tests for all four smells + threshold fallback |
| `internal/mcp/tools.go` / analyze call site | Modify | Invoke `st.AuditCodeHealth(ctx, projectID)` alongside existing audits before `review_architecture` responds |
| `internal/githooks/hooks.go` | Modify | Add optional `checkScopeVsLayer`; `ValidateCommitMessageFromFile` gains an optional `*ScopeLayerContext` param (nil-safe: skip cross-check if nil) |
| `internal/githooks/hooks_test.go` | Modify | Add scope-vs-layer cases (match, mismatch, multi-layer, no-git-context) |
| `PHANES_RULES.md` (generated content) | Convention | New "## 4. Code Health Thresholds" section written via existing `setup_project_rules` tool — no code change needed, since `HandleSetupProjectRules` already writes `rules_markdown` verbatim |

## Interfaces / Contracts

```go
// health.go
func (s *Store) AuditCodeHealth(ctx context.Context, projectID int64) error
func (s *Store) GetFileLayers(ctx context.Context, projectID int64, paths []string) (map[string]string, error)

type codeHealthThresholds struct {
    MaxFunctionLines     int // default 50
    MaxFunctionsPerFile  int // default 20
    MaxNestingDepth      int // default 4
    MaxParamsPerFunction int // default 5
}
func loadCodeHealthThresholds(rulesFilePath string) codeHealthThresholds

// hooks.go
func ValidateCommitMessageFromFile(msgFilePath, rulesFilePath string, layerCtx *ScopeLayerContext) error
type ScopeLayerContext struct {
    ChangedFiles []string
    Store        *store.Store
    ProjectID    int64
}
```

Violations use existing `dna.Violation{Rule, Severity, Location, Message}` with `Rule` values `code-health-long-function`, `code-health-god-object`, `code-health-deep-nesting`, `code-health-too-many-params`.

## Testing Strategy

| Layer | What to Test | Approach |
|-------|-------------|----------|
| Unit | Each smell detector, threshold parsing/fallback, receiver-exclusion in param count | Table-driven, in-memory SQLite fixtures seeding `ast_nodes`/`source_files`, mirroring `sqlite_test.go` |
| Unit | `checkScopeVsLayer` match/mismatch/multi-layer/no-context | Table-driven per `hooks_test.go` existing style |
| Integration | `sqlite.go` self-check regression (35 methods) flagged as God Object | Run `AuditCodeHealth` against the real indexed `internal/store` package |

## Threat Matrix

N/A — no routing, shell, subprocess, VCS/PR automation, executable-file classification, or process-integration boundary is added; this is static AST/source analysis and a regex-based commit-msg check inside the existing trusted `commit-msg` hook flow.

## Migration / Rollout

No migration required. Purely additive: new file, one new audit call, one new optional hook parameter (backward-compatible via nil), new documentation section.

## Open Questions

- [ ] `ValidateCommitMessageFromFile`'s signature changes (adding `*ScopeLayerContext`), which affects `ValidateCommitSha`'s call site. Should wiring instead live only in the CLI command layer (`cmd/phanes-dna`, which already has DB access), keeping `hooks.go`'s exported signature untouched? Needs a decision in sdd-tasks before implementation.
