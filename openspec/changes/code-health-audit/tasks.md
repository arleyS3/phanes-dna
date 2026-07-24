# Tasks: Code Health Audit (Spaghetti-Code Detection)

## Review Workload Forecast

Estimated changed lines: ~550–650
Suggested split: PR 1 (health.go + tests + wiring) → PR 2 (hooks.go scope-vs-layer + tests)
Delivery strategy: ask-on-risk

Decision needed before apply: Yes
Chained PRs recommended: Yes
Chain strategy: stacked-to-main
400-line budget risk: High

### Suggested Work Units

| Unit | Goal | PR | Focused test | Runtime harness | Rollback |
|---|---|---|---|---|---|
| 1 | `AuditCodeHealth`, 4 smells, wired into `review_architecture` | PR 1 | `go test ./internal/store/... -run CodeHealth -v` | `go run ./cmd/phanes-dna review` (sqlite.go God Object) | Remove call in `tools.go`; delete `health.go`/`health_test.go` |
| 2 | Commit scope-vs-layer warning, CLI wiring | PR 2 | `go test ./internal/githooks/... -run ScopeVsLayer -v` | N/A — no live hook harness in CI | Revert `hooks.go`/`hooks_test.go`; nil-safe param, no migration |

**Open question resolved**: `ValidateCommitMessageFromFile` gets a nil-safe `*ScopeLayerContext` param, populated only from `cmd/phanes-dna` — keeps `githooks` DB-agnostic.

## Phase 1: Foundation

- [x] 1.1 `internal/store/health.go`: define `codeHealthThresholds` struct + `loadCodeHealthThresholds(path string) codeHealthThresholds` (defaults 50/20/4/5).
- [x] 1.2 `internal/githooks/hooks.go`: add `ScopeLayerContext{ChangedFiles []string; FileLayers map[string]string}` (DEVIATION from original task text — see Deviations section below; keeps `githooks` DB-agnostic per design.md's stated goal, avoids import cycle with `internal/store`).

## Phase 2: Core Implementation

- [x] 2.1 `health.go`: `AuditCodeHealth(ctx, projectID) error` — query `source_files`(id, rel_path, layer), `ast_nodes` per file ordered by `start_line`.
- [x] 2.2 Long-function detection: span via next-node delta / file-end fallback → insert `Rule="code-health-long-function"`.
- [x] 2.3 God Object detection: per-file function count vs `MaxFunctionsPerFile` → insert `Rule="code-health-god-object"`.
- [x] 2.4 `computeNestingAndParams(filePath string, startLine int) (depth, params int, err error)`: brace-depth scan, top-level param count excluding Go receiver; err on unreadable file.
- [x] 2.5 Insert `code-health-deep-nesting` / `code-health-too-many-params` only when 2.4 succeeds; skip silently on error.
- [x] 2.6 `GetFileLayers(ctx, projectID, paths []string) (map[string]string, error)` querying `source_files`.
- [x] 2.7 `hooks.go`: `checkScopeVsLayer(scope string, ctx *ScopeLayerContext) (warning string, err error)` — nil-safe skip; warns only if scope matches none of `GetFileLayers` results.

## Phase 3: Integration Wiring

- [x] 3.1 `ValidateCommitMessageFromFile`: accept `layerCtx *ScopeLayerContext`; call `checkScopeVsLayer` after format checks; append warning, never block.
- [x] 3.2 Update `ValidateCommitSha` and other call sites to pass `nil` (no behavior change).
- [x] 3.3 `cmd/phanes-dna` commit-hook command: build `*ScopeLayerContext` from `git diff` files + open `*store.Store`; pass through.
- [x] 3.4 `internal/mcp/tools.go`: call `st.AuditCodeHealth(ctx, projectID)` alongside existing audits before `GetViolations` read; log-and-continue on error.

## Phase 4: Testing

- [x] 4.1 `health_test.go`: long-function exceeds/within threshold.
- [x] 4.2 God Object exceeds/within threshold + `sqlite.go` regression (35 methods flagged).
- [x] 4.3 Deep-nesting flagged + nesting-unavailable skip-without-error.
- [x] 4.4 Param-count exceeds threshold + Go receiver excluded.
- [x] 4.5 Custom threshold honored + missing Section 4 falls back to defaults.
- [x] 4.6 `hooks_test.go`: scope-vs-layer match / mismatch / multi-layer / no-git-context (nil `layerCtx`).
- [x] 4.7 Run `go test ./internal/store/... ./internal/githooks/... ./internal/mcp/...` and `go vet ./...`; confirm combined violation output in one call.

## Phase 5: Docs

- [x] 5.1 Verify `setup_project_rules` output includes "## 4. Code Health Thresholds" with all four keys/defaults (no code change expected).
- [x] 5.2 Update `AGENTS.md` MCP tools: note code-health violations ship inside `review_architecture`.
