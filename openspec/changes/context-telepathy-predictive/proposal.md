# Proposal: Context Telepathy & Predictive State Grafting (Phase 2 & Phase 3)

## Intent

"Context Telepathy & Predictive State Grafting" implements real-time, proactive context assembly. Instead of waiting for the AI agent to run multiple discovery tools sequentially (creating significant latencies), Phanes DNA monitors file mutations using an fsnotify-based watcher. It incrementally re-indexes only the modified file, updates the semantic graph in SQLite, pre-computes the sub-graph prediction (Predictive Intention Graph) using Spring Boot / Go framework semantics, and saves a pre-warmed Caveman micro-bundle. An MCP tool `get_context_telepathy` and resource `telepathy://context` then deliver this pre-calculated context in 0ms.

## Scope

### In Scope
- File watcher daemon (`phanes-dna watch [path]`) using `github.com/fsnotify/fsnotify` to recursively watch project paths.
- Incremental file re-analysis and graph mutation: parse only the changed file, delete its old AST/cards/dependencies, insert new records, and update the semantic dependency graph incrementally.
- SQLite migration (version 3): table `predicted_bundles` to cache predictive contexts.
- Predictive Graph Algorithm: score and retrieve the top related files (using incoming/outgoing dependency edges and framework annotations).
- MCP handler modifications:
  - New MCP tool: `get_context_telepathy(active_file: string)` returning the pre-warmed bundle.
  - New MCP resource: `telepathy://context` returning the latest generated prediction.
  - Integration with `phanes-dna serve`: optionally starts the watcher in the background for the project root if it exists, ensuring zero-configuration operation.

### Out of Scope
- Dynamic network-based intent prediction (we only use local file changes and AST dependencies).
- Full re-indexing of unmodified files inside the watcher loop (watcher must be strictly incremental).

## Reuse vs. New Code

### Existing Reused Files
- `cmd/phanes-dna/main.go`: Wire the new `watch` command and start the watcher automatically in `serve`.
- `internal/store/migrations.go`: Add migration version 3 for `predicted_bundles`.
- `internal/store/sqlite.go`: Add helpers for incremental deletion, insertion, and fetching predicted bundles.
- `internal/mcp/server.go`: Register the new tool and resource.
- `internal/mcp/tools.go`: Implement `HandleGetContextTelepathy`.

### New Files Created
- `internal/store/prediction.go`: Implements the sub-graph predictor algorithm and writes/reads the `predicted_bundles` cache table.
- `internal/watcher/watcher.go`: Implements the `fsnotify` directory watcher, debounced change processor, and calls the incremental compiler/graph updater.
- `openspec/changes/context-telepathy-predictive/design.md`: Detailed architecture decisions.
- `openspec/changes/context-telepathy-predictive/tasks.md`: Actionable task list.
- `internal/watcher/watcher_test.go`: Unit/integration tests for the watcher.
- `internal/store/prediction_test.go`: Unit tests for sub-graph predictions.

## Rollback Plan

- Delete `internal/watcher` and `internal/store/prediction.go` files.
- Revert modifications to `cmd/phanes-dna/main.go`, `internal/mcp/server.go`, `internal/mcp/tools.go`, and `internal/store/sqlite.go`.
- Migration 3 is additive (`predicted_bundles` table) and does not break existing database structures if left in place.

## Success Criteria
- Running `phanes-dna watch` successfully registers and monitors file changes.
- Modifying a single file (e.g. adding a method to a Java/Go file) triggers incremental indexing in `<50ms`, re-evaluating the dependency graph only for the mutated file.
- The `get_context_telepathy` tool returns the pre-warmed Caveman bundle matching the budget limit, containing the signatures and rules of target/source dependencies.
- `go test ./...` and `go vet ./...` pass successfully.
