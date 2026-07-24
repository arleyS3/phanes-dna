# Tasks: Context Telepathy & Predictive State Grafting

## Phase 0: Schema & Store Foundation (TDD)

- [x] 0.1 RED: Write `internal/store/prediction_test.go` verifying:
  - Prediction table migration (migration 3).
  - Writing and reading predicted bundles.
  - Sub-graph prediction algorithm with weights (`injects` > `extends` > `uses`).
- [x] 0.2 GREEN: Implement migration 3 in `internal/store/migrations.go`.
- [x] 0.3 GREEN: Implement SQLite store prediction functions and the scoring logic in `internal/store/prediction.go` and `internal/store/sqlite.go`.
- [x] 0.4 Verify Phase 0 tests pass: `go test ./internal/store/... -run TestPrediction`

## Phase 1: File Watcher & Incremental Indexer (TDD)

- [x] 1.1 RED: Write `internal/watcher/watcher_test.go` verifying:
  - Directory watcher recursive registering.
  - Debounce mechanism on rapid file writes.
  - Call to incremental indexer on file write.
- [x] 1.2 GREEN: Add `github.com/fsnotify/fsnotify` to dependencies.
- [x] 1.3 GREEN: Implement the watcher in `internal/watcher/watcher.go`.
- [x] 1.4 GREEN: Integrate incremental indexing (reparse, delete old, insert new, update graph, generate prediction) inside the watcher handler.
- [x] 1.5 Verify Phase 1 tests pass: `go test ./internal/watcher/...`

## Phase 2: Wiring Subcommands & MCP Server

- [x] 2.1 GREEN: Add `watch` subcommand to `cmd/phanes-dna/main.go`.
- [x] 2.2 GREEN: Update `serve` subcommand in `cmd/phanes-dna/main.go` to automatically spawn the background watcher for the project root if it exists.
- [x] 2.3 GREEN: Register MCP Tool `get_context_telepathy` and MCP Resource `telepathy://context` in `internal/mcp/server.go` and `internal/mcp/tools.go`.
- [x] 2.4 Verify all unit tests and builds pass: `go test ./...` and `go build -o phanes-dna ./cmd/phanes-dna`.
