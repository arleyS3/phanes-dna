<div align="center">

<h1>Phanes DNA</h1>

<p><strong>Phanes DNA — Resident Software Architect & Context Governance Platform for AI Coding Agents.</strong></p>

<p>
<img src="https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go&logoColor=white" alt="Go 1.25+">
<img src="https://img.shields.io/badge/MCP-stdio-purple" alt="MCP Server">
<img src="https://img.shields.io/badge/SQLite-zero--CGO-blue" alt="Zero CGO SQLite">
<img src="https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey" alt="Platform">
</p>

</div>

---

## What It Does

**Phanes DNA** is a zero-dependency, resident-software-architect platform that discovers, indexes, and compresses architectural rules and AST structure from multi-stack repositories, serving them to AI coding assistants via the Model Context Protocol (MCP).

**The Problem**: AI coding agents lose architectural context across sessions. They violate layer boundaries — calling raw DB queries from a UI controller, skipping the service layer, or importing from forbidden packages. Every session starts cold.

**The Solution**: Phanes DNA acts as an in-process architect. It parses multi-stack codebases, indexes a semantic dependency graph (annotation-aware, import-scoped), compresses context into **symbol cards under a hard token budget** (91.6% smaller than whole-file context), applies **Caveman Filtering** to architectural prose, and gates code via Git hooks.

**No LLM required**: Phanes DNA does not call, configure, or depend on any AI provider. It is a pure MCP tool server — the AI coding agent connecting to it is the only LLM involved.

---

## Key Features

### Symbol Card Packing + Deterministic Token Budget

- Source code is never shipped verbatim. Each top-level type or function is indexed as a **symbol card**: file, layer, annotations, member signatures — no bodies.
- Payloads measured at **91.6% fewer bytes** than whole-file context on this repository.
- Every `get_project_dna` response is capped by `PHANES_CONTEXT_BUDGET` (default 800 tokens).
- When the payload does not fit, a fixed prune ladder runs and the response discloses which rung was applied: `full` → `no-fields` → `no-member-annotations` → `signatures-only` → `headers-only` → `names-only`.

### Semantic Dependency Graph

- 6 typed edges: `injects` (1.0), `extends`/`implements` (1.0), `exposes` (1.0), `persists` (0.95), `uses` (0.9).
- **Import-scoped resolution**: only symbols from the same file, same package, or explicitly imported produce edges. Comments and string literals never do.
- Zero false positives from strings: 33 edges in 15.5ms vs 641 in 3.79s with the retired regex resolver.

### Multi-Stack AST Parsing

| Language | Engine | What's Extracted |
|---|---|---|
| **Java** | `go-tree-sitter` (Java grammar) | Classes, interfaces, records, enums, methods, fields, annotations, constructors, supertypes, Spring Boot annotations, layer classification |
| **Go** | Native `go/parser` | Structs, interfaces, functions, methods (with receivers), field types, imports |
| **Python** | `go-tree-sitter` (Python grammar) | Classes, functions, layer heuristics |
| **TypeScript / JS** | `go-tree-sitter` (TS/JS grammar) | Classes, functions, JSDoc comments, routes |

### Caveman Prose Filter

Strips courtesies, hedging, connectors, and unneeded articles from architectural prose (rules, violation messages), reducing those strings by up to 65%. Targets natural language — code reduction comes from card packing.

### Deterministic Token Estimator

Uses `max(ceil(runes/4), words)` — stable, reproducible, and independent of any external tokenizer. The same input with the same budget always produces the same output.

### Git Hooks Integration

Install pre-commit & pre-push hooks (`phanes-dna hooks install`) to block architectural violations in milliseconds. Validates commit messages against Conventional Commits specification.

The hooks are **fail-closed**: they block by default and the decision never depends on an environment variable an AI agent could unset. They run quality rings by stack — for Go: `gofmt`, `go vet`, `go build`, `go test` (pre-push adds `-race`) — and skip cleanly when no `go.mod` is present. Layer violations block with zero tolerance; code-health findings are reported as warnings, with their ceiling enforced by the CI ratchet. A one-off bypass is available via `PHANES_ALLOW_UNSAFE_COMMIT=1` and is recorded in `.phanes/bypass.log`.

### Quality Rings

Gates are ordered by cost, so the cheap ones run on every commit and the expensive ones only where the cost amortizes.

| Ring | Gate | pre-commit | pre-push | CI |
|---|---|---|---|---|
| 1 | `gofmt`, `go vet`, `go build` | ✅ | ✅ | ✅ |
| 2 | `go test` (`-race` on push/CI) | ✅ | ✅ | ✅ |
| 3 | Layer violations (zero tolerance) | ✅ | ✅ | ✅ |
| 3 | Code health (ratchet) | warn | warn | ✅ |
| 4 | Coverage: total ratchet + diff coverage | — | ✅ | ✅ |
| 5 | Mutation testing, diff-scoped | — | ✅ | ✅ |
| 6 | Invariant fuzzing | seeds | seeds | ✅ |

**Ratchets, not targets.** Existing debt is accepted as the ceiling and may only shrink, recorded in `.phanes/quality-baseline.env`. A gate that fails on day one gets disabled or has its thresholds quietly lowered; a ratchet gets respected.

**Ring 4 vs Ring 5** answer different questions, and neither replaces the other:

- Ring 4 (coverage) asks *do tests exist for this change?* The per-file check matters because the aggregate diff percentage dilutes: an untested 8-statement function inside a 178-statement diff still scores 92%.
- Ring 5 (mutation) asks *would those tests notice if the behavior changed?* It mutates the code and requires the suite to fail. A surviving mutant is a change no test detects — the failure mode of a test written by the same author as the code.
- Ring 5 **cannot** catch untested code: the engine is coverage-guided, so mutants on uncovered lines are skipped and can never survive. That gap is exactly what Ring 4 covers.

Ring 5 requires the mutation engine, pinned because it is pre-1.0:

```bash
go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0
```

Both gates skip cleanly when their tooling or `go.mod` is absent, so a fresh clone is never blocked by a missing optional dependency.

**Ring 6 (fuzzing)** states invariants instead of examples: the token ceiling is never exceeded for any input, the prune ladder is monotonic, and a sandbox path never escapes the project root. Fuzz targets double as ordinary unit tests over their seed corpus, so a violated invariant fails `go test` even without `-fuzz`; CI additionally spends bounded time searching for new counterexamples.

Measured on `internal/dna`, properties and targeted tests are not interchangeable. Adding six property tests moved mutation efficacy from 69.41% to 70.35%. Adding targeted assertions moved it to 86.71%. A mutant can change internal behavior while still satisfying an invariant, so properties cannot detect it — they guard contract-level guarantees across an input space, while targeted tests guard branch behavior.

### Predictable Context Telepathy

When the file watcher detects changes, it re-indexes the affected file and pre-warms a predicted context bundle. MCP agents can hot-read the latest bundle through a dedicated resource endpoint.

### One-Command MCP Setup

`phanes-dna setup` auto-configures MCP stdio entries for **Claude Desktop**, **Cursor**, **Antigravity**, **OpenCode**, **Amazon Q Developer**, and **Kiro**.

---

## Quick Start

### Install (Recommended)

**macOS / Linux**

```bash
curl -fsSL https://raw.githubusercontent.com/arleyS3/phanes-dna/main/scripts/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/arleyS3/phanes-dna/main/scripts/install.ps1 | iex
```

### Build from Source

Requires **Go 1.25+**:

```bash
git clone https://github.com/arleyS3/phanes-dna.git
cd phanes-dna
go build -o phanes-dna ./cmd/phanes-dna
```

### First Use

```bash
# Run health checks
phanes-dna doctor

# Analyze your project
phanes-dna analyze .

# Review architecture violations
phanes-dna review
```

---

## Interactive Terminal UI

Run `phanes-dna` without arguments to open the interactive CLI menu:

```bash
phanes-dna
```

---

## CLI Command Reference

| Command | Description |
|---|---|
| `phanes-dna` | Launch interactive terminal UI menu |
| `phanes-dna analyze [path]` | Scan and index source files into local SQLite store, build semantic dependency graph |
| `phanes-dna serve` | Launch stdio MCP server for AI coding agents (includes file watcher) |
| `phanes-dna watch [path]` | Start recursive file watcher with predictive context pre-warmer |
| `phanes-dna review [--strict] [--ci] [--dry-run]` | Audit architecture compliance; `--dry-run` reports findings without a blocking exit code |
| `phanes-dna test-rules [path]` | Run isolated YAML architecture-rule fixtures (default: `.phanes/rules_test.yaml`) |
| `phanes-dna graph` | Generate interactive Mermaid architecture diagram into `PHANES_ARCHITECTURE.md` |
| `phanes-dna setup [agent]` | Auto-configure MCP stdio entry for AI assistants (`claude`, `cursor`, `antigravity`, `opencode`, `amazonq`, `kiro`, `all`) |
| `phanes-dna setup-rules` | Interactive questionnaire to generate `PHANES_RULES.md` |
| `phanes-dna hooks install\|uninstall [type]` | Install or remove Git hooks (pre-commit, commit-msg, pre-push, post-commit) |
| `phanes-dna review-commit <msg_file>` | Validate a commit message against project conventions |
| `phanes-dna review-commit-sha <sha>` | Validate an existing commit by SHA |
| `phanes-dna create-checkpoint <name>` | Save a checkpoint snapshot of the current dependency graph |
| `phanes-dna restore-checkpoint <name>` | Restore the dependency graph from a saved checkpoint |
| `phanes-dna list-checkpoints` | List all saved project dependency checkpoints |
| `phanes-dna review-degradation` | Compare current architecture and cycles against the last checkpoint |
| `phanes-dna heatmap` | Display dependency edge changes and churn frequency over time |
| `phanes-dna doctor` | Execute environment health & ecosystem diagnostics |
| `phanes-dna version` | Display binary version |

---

## MCP Integration

### Automatic Setup

```bash
phanes-dna setup
```

Select your AI agent from the interactive TUI. Restart the agent to auto-discover Phanes DNA tools.

### Manual Configuration

Add to your agent's MCP JSON configuration:

```json
{
  "mcpServers": {
    "phanes-dna": {
      "command": "phanes-dna",
      "args": ["serve"]
    }
  }
}
```

### Available MCP Tools

Once connected, agents can call:

| Tool | Description |
|---|---|
| `get_project_dna(query)` | Keyword search over indexed symbol cards, returned under a hard token ceiling |
| `review_architecture()` | Returns layer violations, code health issues, naming convention breaches |
| `setup_project_rules(rules_markdown)` | Write/update `PHANES_RULES.md` and sync rules into SQLite |
| `get_callers(symbol)` | Traverse the semantic graph upward (who calls/uses this symbol) |
| `get_callees(symbol)` | Traverse the semantic graph downward (what does this symbol use) |
| `get_impact_radius(symbol, levels)` | Transitive caller trace (blast radius) up to N levels |
| `validate_code(file_path, content)` | Validate proposed imports against project constraints + pre-flight sandbox compilation |
| `get_context_telepathy(active_file)` | Get the pre-warmed predicted context bundle for a file |

---

## Environment Variables

| Variable | Default | Description |
|---|---|---|
| `PHANES_DB_PATH` | `phanes.db` | Path to the SQLite database |
| `PHANES_CONTEXT_BUDGET` | `800` | Hard token ceiling for `get_project_dna` responses |
| `PHANES_WATCHER_MODE` | `fsnotify` (auto-detects watchman) | File watcher mode: `fsnotify`, `watchman`, or `git` |
| `PHANES_ALLOW_UNSAFE_COMMIT` | unset | Set to `1` for a one-off bypass of a failing Git hook gate. Every bypass is appended to `.phanes/bypass.log`, and CI still rejects the violation. |

---

## Configuration, Observability, and Rule Fixtures

Create `.phanes/config.yaml` in the project root to configure analysis and MCP behavior. Environment variables override the file for deployment compatibility.

```yaml
analysis:
  exclude_patterns: ["*_test.go", "vendor/"]
  parallel_workers: 4
rules:
  strict_mode: true
  custom_rules_path: "./custom-rules/" # Markdown rule files; later files override base rules
  language: es                           # en, es, de
  technical_terms: ["MCP", "OpenTelemetry", "Prometheus"]
mcp:
  rate_limit: 100/min
  timeout: 30s
context:
  budget: 800
storage:
  database_path: phanes.db
observability:
  listen_addr: "127.0.0.1:9464" # disabled when omitted
```

With `observability.listen_addr` enabled, `serve` exposes `GET /healthz` for load balancers and `GET /metrics` in Prometheus text format. MCP tool calls create OpenTelemetry spans via the process-wide provider, so connect your preferred exporter/provider in the host process when trace export is required.

Rule fixtures exercise the production import-based audit in isolated SQLite stores:

```yaml
# .phanes/rules_test.yaml
- name: "Repository should not depend on UI"
  code: |
    class Repo { void save() { new UI().alert(); } }
  should_fail: true
```

Use explicit `source_layer`, `target_layer`, and `target_symbol` when a case name cannot be inferred. Run fixtures with `phanes-dna test-rules`.

## Architecture

```
phanes-dna analyze
  │
  ├── filepath.Walk
  │     └── Registry.GetAnalyzer(path) → Analyzer.AnalyzeFile(path) → SourceFile
  │           ├── store.InsertSourceFile()
  │           ├── store.InsertASTNode()
  │           └── store.InsertChunk()     ← symbol cards
  │
  └── store.BuildSemanticGraph()
        └── import-scoped edge resolution → dependencies table

phanes-dna serve
  ├── watcher (background fsnotify, incremental re-index)
  └── mcp.ServeStdio()
        └── Agent calls MCP tools → handlers → store → budget-fitting → response

Internal packages:
  analyzer/     → Multi-stack AST parsing (tree-sitter + go/parser)
  dna/          → Domain models, symbol cards, Caveman compression, token budget
  doctor/       → Environment health diagnostics
  generator/    → Code scaffolding following project conventions
  githooks/     → Git hook installation and validation
  mcp/          → MCP stdio server with token-budget governance
  setup/        → Agent configuration installer and rule generation
  store/        → SQLite persistence, semantic graph, vector similarity, code health
  tui/          → Interactive terminal UI
  watcher/      → fsnotify file watcher with debounced incremental indexing
```

---

## License

Distributed under the [MIT License](LICENSE).
