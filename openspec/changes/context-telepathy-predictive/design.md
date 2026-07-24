# Design: Context Telepathy & Predictive State Grafting (Phase 2 & Phase 3)

## Context

Phanes DNA has a semantic dependency graph and a line-oriented Caveman symbol card representation. However, these are currently query-bound (the user has to issue a query, wait for the AI to call `get_project_dna`, and run a SQLite search). We now make this process proactive and real-time.

## Goals

1. **Reactive File Watcher**: A background daemon thread/process that listens to file changes using `fsnotify` and updates the indexed AST/dependencies incrementally in `<50ms`.
2. **Predictive Context Assembly**: A scoring algorithm that runs immediately after a file modification, following the dependency graph from the modified file to calculate the most probable next context.
3. **Pre-warmed Bundling**: Store the predicted Caveman card bundle in a SQLite table (`predicted_bundles`) for zero-latency retrieval.
4. **Zero-Latency MCP Access**: Expose `get_context_telepathy` tool and `telepathy://context` resource so the AI agent receives the correct context in 0ms.

## Architecture Decisions

### ADR 1: Incremental Mutator rather than Full Project Walk
Walking and parsing a whole project on every save is wasteful. The watcher must perform an incremental mutation:
1. Compare FNV-1a hash. If identical, skip.
2. Delete old AST nodes, chunks, and dependencies for the single changed file path.
3. Reparse the single file, insert its new AST nodes and chunks.
4. Rebuild the semantic dependency graph (using the existing `BuildSemanticGraph` which resolves references project-wide in ~15ms).

### ADR 2: Schema Migration for `predicted_bundles`
We introduce a single new table `predicted_bundles` to cache the pre-warmed context:
```sql
CREATE TABLE IF NOT EXISTS predicted_bundles (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    project_id    INTEGER NOT NULL,
    trigger_file  TEXT NOT NULL,
    bundle_text   TEXT NOT NULL,
    updated_at    TEXT NOT NULL,
    FOREIGN KEY (project_id) REFERENCES projects(id) ON DELETE CASCADE,
    UNIQUE(project_id, trigger_file)
);
CREATE INDEX IF NOT EXISTS idx_predicted_bundles_trigger ON predicted_bundles(project_id, trigger_file);
```
**Rationale**: Keeps the pre-warmed bundles persistent across restarts and decoupled between the watcher and serve processes.

### ADR 3: Sub-Graph scoring & prediction algorithm
Given a trigger file $F$:
1. Retrieve all type nodes in $F$.
2. Query direct dependencies (outgoing and incoming) in SQLite:
   - `SELECT src_node_id, tgt_node_id, dep_type FROM dependencies WHERE src_node_id = ? OR tgt_node_id = ?`
3. Associate each related node's enclosing file with a score:
   - `injects`: 100 points
   - `implements`/`extends`: 90 points
   - `exposes`: 80 points
   - `persists`: 80 points
   - `uses`: 60 points
4. Retrieve the symbol cards for the trigger file $F$ and the top files sorted by score (up to 5 files).
5. Pack the cards, apply `dna.FitBudget` to fit within the `PHANES_CONTEXT_BUDGET` ceiling, and save the result in `predicted_bundles`.

### ADR 4: Background Watcher in Serve Mode
Running a separate watch daemon adds operational overhead for developers. While we expose a `watch` subcommand, the `serve` command must automatically start the watcher in a background goroutine for the registered project root directory.

## Testing Strategy
- `watcher_test.go`: Test that creating/modifying a file in a watched directory triggers the callback, debounces multiple rapid saves, and updates the database.
- `prediction_test.go`: Test that the predictive algorithm yields correct related files and scores, and respects the budget.
