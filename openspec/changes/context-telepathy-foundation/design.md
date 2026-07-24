# Design: Context Telepathy Foundation

## Context

Verified starting state (read before writing this design):

- `cmd/phanes-dna/main.go:265-275` — one `chunks` row per file holding the full file text; `EndLine` is set to `len(sf.AST)`, which is a node count, not a line number.
- `internal/mcp/tools.go:HandleGetProjectDNA` — `SearchText(ctx, query, 5)` then `dna.Compress(..., dna.Normal)`; no size ceiling of any kind.
- `internal/dna/compress.go` — four prose regexes; nothing code-aware.
- `internal/store/sqlite.go:226-410` (`ResolveDependencies`) — per-definition regex compiled, then every line of every other file scanned; enclosing node = first row with `start_line <= lineNum` over a `ORDER BY start_line DESC` result set, then `break`.
- `internal/analyzer/java.go` — flat `file.AST`; annotations attached as `ASTNode.Children`; `InsertASTNode` marshals `Children` into `ast_nodes.annotations_json`. Field nodes carry the *variable* name only; methods carry no parameter or return information.
- `internal/analyzer/golang.go` — imports, `TypeSpec` as `struct_or_interface`, `FuncDecl` as `function` (methods prefixed `Method:`); no signature data.
- MCP surface (`internal/mcp/server.go`) — 7 tools; `mcp-go v0.8.5` exposes `AddTool`/`AddResource`/`AddPrompt`/`SendNotificationToClient` only.

## Goals / Non-Goals

**Goals**
- Make the *payload* small and structurally lossy-by-design instead of textually complete.
- Make the token ceiling deterministic: same input + same budget ⇒ byte-identical output, always within budget.
- Make graph edges mean something a Spring Boot or Go architecture reasoner can use.

**Non-Goals**
- Prediction, watching, caching, or pre-warming (Phase 2).
- New MCP tools or transport changes (Phase 3).
- Perfect call-graph precision. Import-scoped resolution is the target, not type inference.

## Decisions

### ADR 1: Canonical line-oriented card format instead of arbitrary text compression

`dna.Compress` cannot shrink code because it targets prose. Rather than write a "code minifier", Phanes DNA emits its own canonical format and never emits raw source:

```
F:app/order/OrderService.java|service
@Service @Transactional
C:OrderService
 x:OrderRepository repo @Autowired
 m:save(Order):Order @Transactional
 m:findById(Long):Optional<Order>
```

Line prefixes: `F:` file+layer, `C:` type, ` m:` method, ` x:` field, bare `@` annotation lines. **Rationale**: pruning becomes a line-class filter, which is trivially deterministic and unit-testable, and the LLM receives signatures — the only part it actually needs to write a caller. **Consequence**: method bodies are unrecoverable through `get_project_dna`; agents needing a body must read the file, which is the correct division of labour.

### ADR 2: Deterministic prune ladder with hard truncation as the final rung

`FitBudget` applies stages in a fixed order and stops at the first stage that fits:

| Stage | Effect |
|---|---|
| `StageFull` | everything |
| `StageNoFields` | drop ` x:` lines |
| `StageNoMemberAnnotations` | strip trailing `@...` from member lines |
| `StageSignaturesOnly` | drop type-level annotation lines |
| `StageHeadersOnly` | drop ` m:` lines — keep `F:`/`C:` |
| `StageNamesOnly` | keep `F:` lines only |
| hard truncate | cut lines from the tail, append `dna.PruneMarker` (`…`) |

**Rationale**: a budget that can be exceeded is not a budget. The ladder guarantees monotonic size reduction; truncation guarantees the ceiling. `FitBudget` reports the stage applied so the response can state what was dropped. **Alternative rejected**: proportional/round-robin trimming across files — non-deterministic ordering and harder to explain to the agent.

### ADR 3: Token estimation is a documented heuristic, not a tokenizer

`EstimateTokens(s) = max(ceil(len(s)/4), wordCount(s))`. **Rationale**: shipping a real BPE tokenizer would add a dependency and per-model divergence for a value used only as a budget gate. The `max` with word count prevents underestimating symbol-dense lines where the chars/4 rule is too generous. **Consequence**: the ceiling is approximate against any specific model's tokenizer; it is exact and reproducible against our own estimator. Documented in the spec, not hidden.

### ADR 4: Enrich `ASTNode.Children` — no schema change for AST data

Signatures, parameter types, field types, `extends`/`implements` ride as extra `ASTNode` children (`param`, `returns`, `field_type`, `extends`, `implements`), which `InsertASTNode` already serializes into `ast_nodes.annotations_json`. **Rationale**: the column already stores the full child JSON including each child's `Type`, so annotation readers keep working and no migration is needed for AST data. **Consequence**: the column name understates its content; documented in the design rather than renamed, to avoid a rewrite of every reader in this change.

### ADR 5: Import-scoped resolution replaces the full-text regex scan

`BuildSemanticGraph` builds a project symbol table (`class`, `struct_or_interface`) and, per file, an import set from that file's own `import` nodes. A reference resolves only when the target is imported by the referencing file or lives in the same package/directory. Reference *sources* are the enriched AST children (field types, parameter types, returns, extends/implements) — never raw file lines. **Rationale**: kills comment/string false positives and the O(defs × files × lines) scan in one move. **Consequence**: dynamic or reflective wiring is invisible; acceptable, and honest, versus fabricating edges.

Enclosing-class attribution is fixed: nodes are loaded `ORDER BY start_line ASC` and the enclosing type is the **last** type node whose `start_line <= member.start_line`.

### ADR 6: Semantic edge taxonomy with confidence

| `dep_type` | Source | Confidence |
|---|---|---|
| `injects` | `@Autowired`/`@Inject` field, or field/constructor param of an `@Service`/`@Component`/`@RestController`/`@Controller`/`@Repository` class | 1.0 |
| `extends` / `implements` | Java superclass / super-interfaces | 1.0 |
| `exposes` | `@RestController`/`@Controller` class → its `@*Mapping` methods | 1.0 |
| `persists` | edge whose target type is `@Repository`/`@Entity` annotated | 0.95 |
| `uses` | resolvable field/param/return type reference | 0.9 |

Precedence when several rules match: `injects` > `exposes` > `persists` > `uses`.

`calls` is deliberately absent. Indexed AST data holds declarations, not call sites; inferring calls from text is the exact failure mode this change retires. It returns when bodies are re-parsed (Phase 2).

Stored in the existing `dependencies` table; migration 2 adds `confidence`. **Rationale**: consumers (`get_callers`, `get_impact_radius`, and Phase 2's bundle scorer) can prune by relationship kind and confidence — this is the "domain-aware pruning" the proposal promises, and it is impossible with a single `uses` bucket.

### ADR 7: fsnotify deferred, not rejected

fsnotify is the agreed watcher for Phase 2 (pure Go, no CGO, real change events instead of polling). It is **not** added in this change because nothing here watches files; adding the module now would ship an unused dependency. Recorded here so Phase 2 does not relitigate it.

## Architecture

```
analyze
  ├─ analyzer.AnalyzeFile        → dna.SourceFile (AST + enriched children)
  ├─ dna.CardsFromFile           → []SymbolCard
  ├─ dna.PackCards               → canonical card text ──► chunks (one row per type/func)
  └─ store.BuildSemanticGraph    → dependencies(dep_type, confidence)

get_project_dna(query)
  ├─ store.SearchText            → matching card rows
  └─ dna.FitBudget(cards, PHANES_CONTEXT_BUDGET) → capped text + stage report
```

## Schema Reuse Constraints

- **No new tables.** `chunks` changes granularity only (one row per top-level symbol; `chunk_idx` = symbol ordinal, as `SearchText` already scans `chunk_idx` into `Chunk.StartLine`).
- **One additive migration** (version 2): `ALTER TABLE dependencies ADD COLUMN confidence REAL NOT NULL DEFAULT 1.0` + `CREATE INDEX idx_dependencies_type ON dependencies(dep_type)`.
- `ast_nodes`, `source_files`, `projects`, `layer_rules`, `violations` untouched.

## Testing Strategy

- `tokens_test.go`: determinism, monotonicity, empty input, symbol-dense lines.
- `pack_test.go`: card extraction from a Java and a Go `SourceFile`; canonical format; stable ordering; no body text ever emitted.
- `budget_test.go`: each ladder stage triggers at the right budget; output never exceeds budget; hard-truncation marker; determinism across runs.
- `graph_test.go`: `injects` from `@Autowired`; comment/string mention produces no edge; unimported same-named type produces no edge; enclosing-class attribution with multiple types per file; `extends`/`implements`; confidence values.
- Dogfood: `analyze` + `review` on this repository, plus a before/after payload measurement for the success criteria.
