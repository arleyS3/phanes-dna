# Tasks: Context Telepathy Foundation

## Review Workload Forecast

Estimated changed lines: ~1100–1300
Suggested split: PR 1 (Phase 0: payload + budget + analyzer enrichment) → PR 2 (Phase 1: semantic graph + migration)
Delivery strategy: ask-on-risk
Chained PRs recommended: Yes
Chain strategy: stacked-to-main
400-line budget risk: High

### Suggested Work Units

| Unit | Goal | PR | Focused test | Runtime harness | Rollback |
|---|---|---|---|---|---|
| 1 | `tokens.go`, `pack.go`, `budget.go` + symbol chunks + budget in `get_project_dna` | PR 1 | `go test ./internal/dna/... -v` | `./phanes-dna analyze` then a `get_project_dna` call | Delete 3 files; revert `main.go`/`tools.go` diffs |
| 2 | Analyzer enrichment + `graph.go` + migration 2 | PR 2 | `go test ./internal/store/... ./internal/analyzer/... -v` | `./phanes-dna analyze && ./phanes-dna review` | Restore `ResolveDependencies`; delete `graph.go`; migration is additive |

## Phase 0.1: RED — Payload & Budget Tests

- [x] 0.1.1 `internal/dna/tokens_test.go`: determinism, symbol-dense word-count floor, empty input, monotonic growth.
- [x] 0.1.2 `internal/dna/pack_test.go`: Java class card (annotations + members), nearest-preceding-type attribution, Go struct + free functions, imports/packages excluded, stable ordering, no body text.
- [x] 0.1.3 `internal/dna/budget_test.go`: fits-as-is, each ladder stage triggered by a shrinking budget, budget never exceeded, hard-truncation marker, determinism.
- [x] 0.1.4 Confirm RED: `go test ./internal/dna/...` fails to build (symbols undefined).

## Phase 0.2: GREEN — Payload & Budget Implementation

- [x] 0.2.1 `internal/dna/tokens.go`: `EstimateTokens`.
- [x] 0.2.2 `internal/dna/pack.go`: `SymbolCard`, `Member`, `CardsFromFile`, `PackCards` (canonical `F:`/`C:`/`@`/` m:`/` x:` format).
- [x] 0.2.3 `internal/dna/budget.go`: `PruneStage`, `BudgetResult`, `FitBudget` ladder + hard truncation.
- [x] 0.2.4 `go test ./internal/dna/...` green.

## Phase 0.3: Wiring

- [x] 0.3.1 `cmd/phanes-dna/main.go` `runAnalyze`: build cards via `dna.CardsFromFile`, insert one chunk per card with `PackCards` content; drop the whole-file chunk.
- [x] 0.3.2 `internal/mcp/tools.go` `HandleGetProjectDNA`: assemble matched card text, apply `FitBudget` with `PHANES_CONTEXT_BUDGET` (default 800, invalid → default), disclose applied stage.
- [x] 0.3.3 `internal/mcp/tools_test.go`: budget-respected and invalid-budget-fallback cases.

## Phase 1.1: RED — Analyzer & Graph Tests

- [x] 1.1.1 `internal/analyzer/enrichment_test.go`: `param`/`returns` children on a method, `field_type` on a field, `extends`/`implements` children, `@Service` annotation still present. (DEVIATION: new file instead of extending `java_test.go`, keeping the existing sample test untouched.)
- [x] 1.1.2 Go enrichment covered in the same `enrichment_test.go`: `param`/`returns` children, struct `field_type` children, receiver captured.
- [x] 1.1.3 `internal/store/graph_test.go`: comment/string mention ⇒ no edge; unimported same-named type ⇒ no edge; same-package resolution; enclosing-type attribution with two types per file; `injects` from `@Autowired`; `injects` from constructor param of `@Service`; `persists` for `@Repository` target; `uses` fallback; `extends`/`implements`; confidence per type; idempotent rebuild. (Written as `package store_test` and driven through the real analyzers over on-disk Java fixtures, so the comment/string scenarios are genuine end-to-end evidence.)
- [x] 1.1.4 Confirm RED.

## Phase 1.2: GREEN — Semantic Graph Implementation

- [x] 1.2.1 `internal/analyzer/java.go`: `fieldChildren`, `methodChildren`, `classChildren` (params, return type, field type, supertypes) attached as `ASTNode` children.
- [x] 1.2.2 `internal/analyzer/golang.go`: params/results/receiver + struct field types as children (via `go/types.ExprString`).
- [x] 1.2.3 `internal/store/migrations.go`: migration 2 — `dependencies.confidence` + `idx_dependencies_type`.
- [x] 1.2.4 `internal/store/graph.go`: symbol table, per-file import sets, enclosing-type resolver (last `start_line <= member`), edge classifier + confidence, idempotent clear-then-insert.
- [x] 1.2.5 Removed `Store.ResolveDependencies` (194 lines) from `sqlite.go`; `runAnalyze` calls `BuildSemanticGraph`.
- [x] 1.2.6 `go test ./internal/store/... ./internal/analyzer/...` green.

## Phase 2: Verification

- [x] 2.1 `go vet ./...` and `go test ./...` pass.
- [x] 2.2 `go build -o phanes-dna ./cmd/phanes-dna` succeeds.
- [x] 2.3 Dogfood: `analyze` + `review` + `graph` on this repository; live `get_project_dna` probed over real MCP stdio.
- [x] 2.4 Measurements recorded below.

## Phase 3: Docs

- [x] 3.1 `AGENTS.md`: `PHANES_CONTEXT_BUDGET`, card format, prune ladder, semantic edge types and confidences.
- [x] 3.2 `README.md`/`README.es.md`: compression claim split into prose Caveman filtering vs. code card packing, with the measured figure.
- [x] 3.3 Deviations and measurements recorded here.

## Measurements (this repository, 44 indexed files)

| Metric | Before | After |
|---|---|---|
| Context payload bytes | 291,900 (1 whole-file chunk per file) | 24,550 (281 symbol cards) — **91.6% smaller** |
| Largest single payload unit | whole file | 1,781 bytes |
| Dependency edges | 641 | 33 (**19.4× fewer**, comment/string false positives gone) |
| Graph build time | 3.795 s | 15.5 ms (**~244× faster**) |
| Live `get_project_dna` response | uncapped (up to 5 whole files) | 121 tokens at `detail=full`, ceiling 800 |

Edge-type distribution on this repo: `uses` 33. Go has no framework annotations, so `injects`/`persists`/`exposes` are exercised by the Java fixture suite in `graph_test.go`, not by this repository.

## Deviations from the original plan

1. **`PruneMarker` is `…`, not `…[PRUNED]`.** A 3-token marker makes the ceiling unachievable at small budgets, which would downgrade the hard guarantee to best-effort. The stage and truncation flag are reported through `BudgetResult` instead of being spent as payload text. Spec and design updated.
2. **`calls` edges dropped from this change.** Only declarations are indexed; synthesising call edges from text is the failure mode being retired. Deferred to the phase that re-parses bodies.
3. **`injects` restricted to fields and constructor parameters** of component classes (plus anything explicitly annotated). An arbitrary method parameter of an `@Service` is not injection.
4. **`get_project_dna` assembles greedily.** Cards are admitted while the payload budget allows and repeated `F:` headers are deduped; without this, 25 candidates always pruned down to `names-only`, returning file names instead of signatures. The first card is always admitted so `FitBudget` still owns the ceiling.
5. **Go methods whose receiver type is declared in another file** keep their qualification (`f:Store.BuildSemanticGraph(...)`) instead of appearing as bare free functions.

## Follow-ups identified (out of scope here)

- `analyze` indexes `_test.go` files, so test symbols compete with production symbols in `get_project_dna` results. Needs an ignore configuration.
- `EndLine` on `dna.Chunk` still carries the card's declaration line; the `chunks` table has no line columns to model a real range.
