# Proposal: Context Telepathy Foundation (Payload Surgery + Semantic Graph)

## Intent

"Context Telepathy" aims to hand an AI agent the exact context it needs in one MCP call instead of 4–8 exploratory calls. Two foundations are missing before any prediction is worth building:

1. **The payload is a whole file.** `runAnalyze` (`cmd/phanes-dna/main.go`) stores one `chunks` row per file with `Content: string(content)` — the entire source. `HandleGetProjectDNA` returns up to 5 of those. `dna.Compress` only strips English prose filler (`please|maybe|however|the`), so on Java/Go sources it removes almost nothing. A single `get_project_dna` call can therefore emit five complete files, and the advertised 40–65% reduction does not apply to code.
2. **The graph is textual, not semantic.** `Store.ResolveDependencies` compiles one regex per definition name and scans every line of every other file (O(defs × files × lines)), so comments and string literals create edges. Enclosing-node attribution takes the *first* `ast_nodes` row with `start_line <= line` and breaks, making attribution order-dependent. `dep_type` only ever holds `uses`/`calls` — no `@Autowired`/`@Repository`/`@Entity` semantics.

This change fixes both: symbol-level payloads with a deterministic token ceiling (Phase 0) and an import-scoped, framework-aware dependency graph (Phase 1). Prediction, watcher, and pre-warmed bundles are deliberately deferred.

## Scope

### In Scope
- `internal/dna/tokens.go`: deterministic `EstimateTokens`.
- `internal/dna/pack.go`: `SymbolCard`/`Member` model, `CardsFromFile`, `PackCards` producing a canonical line-oriented "caveman card" format.
- `internal/dna/budget.go`: `FitBudget` — fixed prune ladder with a hard token ceiling.
- Analyzer enrichment (`internal/analyzer/java.go`, `golang.go`): method signatures (params/returns), field types, `extends`/`implements`, persisted as `dna.ASTNode` children (already serialized into the existing `ast_nodes.annotations_json` column).
- `internal/store/graph.go`: `BuildSemanticGraph` replacing `ResolveDependencies`, with import-scoped symbol resolution and semantic `dep_type` values (`injects`, `implements`, `extends`, `exposes`, `persists`, `uses`). Call-site (`calls`) edges are explicitly deferred — declarations are indexed, call sites are not.
- Migration 2: `dependencies.confidence REAL NOT NULL DEFAULT 1.0` + index on `dep_type`.
- `runAnalyze`: symbol-level chunks instead of one whole-file chunk; call `BuildSemanticGraph`.
- `HandleGetProjectDNA`: enforce `PHANES_CONTEXT_BUDGET` (default 800 tokens) via `FitBudget`.
- Table-driven tests for every new unit.

### Out of Scope
- fsnotify watcher / `phanes-dna watch` daemon (Phase 2).
- `predicted_bundles` table and pre-warmed bundles (Phase 2).
- `get_context_telepathy` tool, MCP resources, host prompt hooks (Phase 3).
- Embeddings / vector search changes (`internal/store/vector.go` untouched).
- Python/TypeScript analyzer enrichment — Java and Go only in this change.

## Capabilities

### New Capabilities
- `context-payload-budget`: symbol-level context cards, deterministic token estimation, and a hard, deterministic token ceiling applied to every `get_project_dna` response.
- `semantic-dependency-graph`: import-scoped, annotation-aware dependency edges with typed relationships and confidence.

### Modified Capabilities
- None externally: tool names, signatures, and the MCP surface are unchanged. `get_project_dna` keeps its contract, changing only payload shape and size.

## Approach

Phase 0 introduces a canonical, line-oriented card format owned by Phanes DNA, which makes pruning deterministic: the ladder drops whole line classes (fields, member annotations, methods) in a fixed order, then hard-truncates as a documented last resort. Phase 1 reuses the existing `ast_nodes`/`dependencies` tables — no new tables — and resolves references through each file's own `import` nodes plus a project symbol table, which removes the full-text scan and its false positives. Both phases land in new files (`pack.go`, `budget.go`, `tokens.go`, `graph.go`) so `sqlite.go` (already flagged as a God Object by our own audit) does not grow.

## Affected Areas

| Area | Impact | Description |
|------|--------|-------------|
| `internal/dna/tokens.go` | New | `EstimateTokens` |
| `internal/dna/pack.go` | New | Card model + `CardsFromFile` + `PackCards` |
| `internal/dna/budget.go` | New | `FitBudget` prune ladder |
| `internal/store/graph.go` | New | `BuildSemanticGraph` |
| `internal/store/migrations.go` | Modified | Migration 2: `confidence` + `dep_type` index |
| `internal/store/sqlite.go` | Modified | Remove `ResolveDependencies` (regex scanner, dead after wiring) |
| `internal/analyzer/java.go` | Modified | Signatures, field types, extends/implements |
| `internal/analyzer/golang.go` | Modified | Signatures, struct field types, receivers |
| `cmd/phanes-dna/main.go` | Modified | Symbol chunks + `BuildSemanticGraph` call |
| `internal/mcp/tools.go` | Modified | Budget enforcement in `get_project_dna` |

## Risks

| Risk | Likelihood | Mitigation |
|------|------------|------------|
| Losing method-body text breaks keyword recall in `SearchText` | High | Accepted and specified: cards keep FQN, annotations, signatures; body-only terms become unsearchable by design. Documented in spec. |
| Migration 2 on existing `phanes.db` files | Med | Additive `ALTER TABLE` with default; existing rows get `confidence=1.0` |
| Semantic graph misses edges the regex scanner caught by accident | Med | `calls`/`uses` fallback retained but import-scoped; graph rebuilt from scratch on each analyze |
| Java signature extraction depends on tree-sitter node names | Med | Tests over real Java fixtures; missing data degrades to empty signature, never errors |
| PR exceeds review budget | High | Chained PRs: Phase 0 first, Phase 1 second (see tasks.md) |

## Rollback Plan

Phase 0 and Phase 1 are separately revertible. Phase 0: revert `main.go` chunking and `tools.go` budget call, delete the three `internal/dna` files — chunk rows are rebuilt on the next `analyze`. Phase 1: restore `ResolveDependencies` and its call site, delete `graph.go`. Migration 2 is additive and safe to leave in place (a `confidence` column with a default breaks no earlier query); no down-migration needed because no data is destroyed.

## Dependencies

- No new Go modules in this change. fsnotify is the agreed watcher library but is introduced in Phase 2, not here.
- Depends on existing `projects`, `source_files`, `ast_nodes`, `dependencies`, `chunks` tables and `dna.ASTNode`/`dna.Chunk`.

## Success Criteria

- [ ] `get_project_dna` output for any query is ≤ `PHANES_CONTEXT_BUDGET` estimated tokens (default 800), verifiably capped.
- [ ] Measured payload reduction ≥ 80% versus current whole-file chunks on this repository.
- [ ] `BuildSemanticGraph` produces zero edges from a symbol name appearing only in a comment or string literal.
- [ ] A Spring `@Autowired`/constructor-injected field yields a `dep_type='injects'` edge attributed to the enclosing class.
- [ ] `ResolveDependencies` regex scanner is gone from `sqlite.go`.
- [ ] `go test ./...`, `go vet ./...`, and `go build -o phanes-dna ./cmd/phanes-dna` all pass.
