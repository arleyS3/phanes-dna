# Proposal: Code Health Audit (Spaghetti-Code Detection)

## Intent

Phanes DNA gives agents architecture-layer feedback but no code-health signal. Long functions, God Objects, deep nesting, and long parameter lists accumulate silently — `internal/store/sqlite.go` proves it (1391 lines, 35 methods). Add static code-health detection to the same review pass, plus a commit-scope sanity check against the diff.

## Scope

### In Scope
- `AuditCodeHealth` in new `internal/store/health.go`: long functions, God Objects, excessive nesting, too many parameters — reusing `ast_nodes`/`source_files`, writing `dna.Violation` rows to `violations`.
- Wire `AuditCodeHealth` into the existing `review_architecture` MCP tool (no new tool).
- Extend `ValidateCommitMessageFromFile` (`internal/githooks/hooks.go`) to warn (not block) when commit scope doesn't match the changed files' layer.
- New "4. Code Health Thresholds" section in `PHANES_RULES.md` (`max_function_lines`, `max_functions_per_file`, `max_nesting_depth`, `max_params_per_function`), written via `setup_project_rules`.
- Table-driven tests for `health.go`.

### Out of Scope
- New MCP tools or SQLite tables/migrations.
- CI coverage-threshold gating.
- Autofix suggestions — detection only.

## Capabilities

### New Capabilities
- `code-health-audit`: Static detection of long functions, God Objects, excessive nesting, excessive parameter counts, surfaced through `review_architecture`, thresholds configurable in `PHANES_RULES.md`.

### Modified Capabilities
- `commit-message-validation`: `ValidateCommitMessageFromFile` gains an optional cross-check comparing Conventional Commit scope against the layer(s) of diffed files, warning on mismatch.

## Approach

Follow `AuditArchitecture`/`AuditNamingConventions`/`AuditNoEmojisInComments` pattern: query `ast_nodes` + `source_files`, evaluate thresholds, insert `dna.Violation`. Isolate in `health.go` so `sqlite.go` doesn't grow further. `HandleReviewArchitecture` calls `AuditCodeHealth` alongside existing audits. hooks.go reuses `AuditArchitecture`'s path-to-layer heuristic where possible (confirm during design).

## Affected Areas

| Area | Impact | Description |
|------|--------|-------------|
| `internal/store/health.go` | New | `AuditCodeHealth` + smell detectors |
| `internal/store/health_test.go` | New | Table-driven tests |
| `internal/mcp/server.go`/handlers | Modified | Call `AuditCodeHealth` in `review_architecture` |
| `internal/githooks/hooks.go` | Modified | Scope-vs-layer check |
| `PHANES_RULES.md` | Modified | New Section 4 |

## Risks

| Risk | Likelihood | Mitigation |
|------|------------|------------|
| Combined PR exceeds review budget | Med | Chained PRs (work-unit-commits) |
| Layer-mapping duplicated vs AuditArchitecture | Med | Reuse existing mapping helper |
| False positives on generated code | Low | Reuse existing scan filters |

## Rollback Plan

Additive only (new file, new audit call, new doc section, new optional warning). Revert by removing the `AuditCodeHealth` call, deleting `health.go`, and reverting the hooks.go diff — no schema/data migration.

## Dependencies

- None external. Depends on existing `ast_nodes`, `source_files`, `violations` tables and `dna.Violation`.

## Success Criteria

- [ ] `review_architecture` flags `sqlite.go` (35 methods, 1391 lines) as a God Object under default thresholds.
- [ ] Thresholds configurable via `PHANES_RULES.md` Section 4 and honored by `AuditCodeHealth`.
- [ ] Mismatched commit scope/layer produces a warning, not a hard block.
- [ ] `go test ./...` and `go vet ./...` pass.
