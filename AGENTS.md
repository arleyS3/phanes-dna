# AGENTS.md — Phanes DNA Agentic Architecture & Developer Guide

Welcome, AI Coding Agent! This document explains the architecture, design principles, and available tooling for **Phanes DNA**.

---

## 🧬 Project Overview

**Phanes DNA** is a zero-dependency, resident-software-architect platform that discovers, indexes, and compresses architectural rules and AST syntax from multi-stack repositories, serving them seamlessly to AI coding assistants via the Model Context Protocol (MCP).

- **Language**: Go 1.25+ (pure Go, zero-CGO SQLite via `modernc.org/sqlite`).
- **Protocol**: MCP (Model Context Protocol stdio server using `mark3labs/mcp-go`).
- **Core Strategy**: Multi-stack AST parsing, Caveman token reduction, vector similarity search, Git hooks gating, and GitHub Actions CI bot.
- **No LLM required**: Phanes DNA does not call, configure, or depend on any AI provider (Ollama, Gemini, Anthropic, etc.) of its own. It is a pure MCP tool server — the AI coding agent connecting to it is the only LLM involved.

---

## 🏛️ Codebase Structure

```
├── cmd/phanes-dna/          # Main CLI entrypoint (analyze, review, serve, setup, hooks, doctor)
├── internal/
│   ├── analyzer/            # Multi-stack AST parsers (Java tree-sitter, Go native AST, Python/TS generic)
│   ├── dna/                 # Core domain models, layer classification, symbol cards (pack.go), token budget (tokens.go, budget.go) & Caveman prose compressor
│   ├── doctor/              # Ecosystem health checks & diagnostics
│   ├── githooks/            # Pre-commit & pre-push POSIX Git hook installers
│   ├── mcp/                 # MCP stdio server handlers (get_project_dna, review_architecture, setup_project_rules, get_callers, get_callees, get_impact_radius, validate_code)
│   ├── setup/                # Auto-configurator for Claude, Cursor, Antigravity, OpenCode
│   ├── store/               # SQLite database & vector similarity search engine
│   └── tui/                 # Interactive CLI terminal UI menu
├── scripts/                 # Single-command installers (install.sh, install.ps1)
├── README.md                # English documentation & Quick Start
└── README.es.md             # Spanish documentation & Quick Start
```

---

## 🛠️ MCP Stdio Tools Exposed to Agents

When `phanes-dna serve` is active, the following tools are available via stdio:

1. **`get_project_dna(query: string)`**:
   - Keyword search across indexed **symbol cards** and layer rules, returned under a hard token ceiling.
   - Payloads are never raw source. Each top-level type/function is a card in the canonical format:
     ```
     F:app/order/OrderService.java|service   ← file | layer
     @Service                                 ← type-level annotations
     C:OrderService                           ← type header (f: for free functions)
      x:OrderRepository repo @Autowired       ← field
      m:save(Order):Order @Transactional      ← method signature (never a body)
     ```
   - `PHANES_CONTEXT_BUDGET` (default 800) is a hard ceiling in estimated tokens covering the whole response. When the payload does not fit, a deterministic prune ladder runs: `full` → `no-fields` → `no-member-annotations` → `signatures-only` → `headers-only` → `names-only`, then whole-line truncation with a `…` marker. Every response opens with `[PHANES CONTEXT] budget=… tokens=… detail=<stage> truncated=<bool>` so you know when detail was withheld.
   - Method bodies are intentionally unreachable through this tool. If you need a body, read the file.
2. **`review_architecture()`**:
   - Audits project layer rules and returns a list of architectural violations.
   - Also runs `AuditCodeHealth` (long functions, God Objects, excessive nesting, too many parameters) in the same pass — code-health violations ship inside this tool's existing output alongside layer violations, with no separate tool call required. Thresholds are configurable via `PHANES_RULES.md`'s "4. Code Health Thresholds" section (`max_function_lines`, `max_functions_per_file`, `max_nesting_depth`, `max_params_per_function`).
3. **`setup_project_rules(...)`**:
   - Writes or updates `PHANES_RULES.md` with architectural dependencies and conventions.
4. **`get_callers(symbol)` / `get_callees(symbol)` / `get_impact_radius(symbol, levels)`**:
   - Traverse the **semantic dependency graph**. Edges are resolved from indexed AST data (field types, parameter types, return types, supertypes) and scoped by each file's own imports or package — a symbol name appearing in a comment or string literal produces no edge.
   - Each edge carries a typed relationship and a confidence value: `injects` (`@Autowired`/`@Inject`, or a field/constructor parameter of an `@Service`/`@Component`/`@Controller`/`@RestController`/`@Repository` class, 1.0), `extends`/`implements` (1.0), `exposes` (controller → its `@*Mapping` methods, 1.0), `persists` (target annotated `@Repository`/`@Entity`, 0.95), `uses` (any other resolvable type reference, 0.9).
   - Call-site (`calls`) edges are NOT produced: only declarations are indexed. Measured on this repository, the retired regex resolver emitted 641 edges in 3.79s; the semantic builder emits 33 in 15.5ms.
5. **`validate_code(file_path, content)`**:
   - Validates proposed imports against project dependency constraints and pre-flight compiles the file in a sandbox.

---

---

## 🤖 Rule Onboarding Protocol (AI Agent Instructions)

Cuando te conectés a un proyecto NUEVO (sin `PHANES_RULES.md`):

1. **Antes de modificar cualquier código**, llamá `onboard_rules()` para ver el estado de configuración del proyecto.
2. Si devuelve `status: "needs_setup"`:
   a. Presentale al usuario las opciones detectadas: framework, arquitectura, idioma de comentarios, convención de commits.
   b. Preguntale qué quiere usar. Hacé preguntas concretas: "¿Arquitectura backend por capas o hexagonal? ¿Comentarios en inglés o español? ¿Conventional Commits?"
   c. Con las respuestas, llamá `setup_project_rules(choices: {...})` con el JSON estructurado.
   d. Guardá en memoria (Engram) que el proyecto ya tiene reglas configuradas para no repetir la pregunta en futuras sesiones.
3. Si devuelve `status: "already_configured"`:
   a. Seguí las reglas al pie de la letra.
   b. Antes de proponer cambios, corré `review_architecture()` para verificar que el código existente no tenga violaciones.
   c. Si hay violaciones, priorizá corregirlas antes de agregar nueva funcionalidad.
   d. El `review --ci` corre en CI y falla si hay violaciones — no podés mergear hasta que estén resueltas.

> Este protocolo asegura que ningún proyecto se modifique sin reglas claras, y que cuando las reglas existen, se cumplan.

---

## 🧪 Verification & Development Commands

Always run full test verification before proposing changes:

```bash
# Run all unit tests across packages
go test -v ./...

# Build binary
go build -o phanes-dna ./cmd/phanes-dna

# Run health diagnostics
./phanes-dna doctor
```

---

## 📜 Commit Policy

Follow Conventional Commits format (`<type>(<scope>): <short description>`) in the language requested by the team or configured via `PHANES_LANGUAGE` / `--lang`.
