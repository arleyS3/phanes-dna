<div align="center">

<h1>Phanes DNA</h1>

<p><strong>Phanes DNA — Arquitecto de Software Residente y Plataforma de Gobernanza de Contexto para Agentes de Código.</strong></p>

<p>
<img src="https://img.shields.io/badge/Go-1.25+-00ADD8?logo=go&logoColor=white" alt="Go 1.25+">
<img src="https://img.shields.io/badge/MCP-stdio-purple" alt="Servidor MCP">
<img src="https://img.shields.io/badge/SQLite-zero--CGO-blue" alt="SQLite sin CGO">
<img src="https://img.shields.io/badge/plataforma-macOS%20%7C%20Linux%20%7C%20Windows-lightgrey" alt="Plataforma">
</p>

</div>

---

## ¿Qué hace Phanes DNA?

**Phanes DNA** es una plataforma sin dependencias externas que actúa como un arquitecto de software residente. Descubre, indexa y comprime reglas arquitectónicas y estructura AST de repositorios multi-stack, sirviéndoselas a asistentes de código basados en IA a través del Model Context Protocol (MCP).

**El Problema**: Los agentes de código pierden el contexto arquitectónico entre sesiones. Violan los límites de capa — llamando a consultas SQL directas desde un controlador, saltándose la capa de servicios, o importando desde paquetes prohibidos. Cada sesión arranca en frío.

**La Solución**: Phanes DNA analiza el repositorio, indexa un grafo semántico de dependencias (consciente de anotaciones, acotado por imports), comprime el contexto en **fichas de símbolo bajo un techo duro de tokens** (91,6% menos que el archivo completo), aplica **Caveman Filtering** a la prosa arquitectónica, y protege el código mediante hooks de Git.

**No requiere LLM propio**: Phanes DNA no llama, configura ni depende de ningún proveedor de IA. Es un servidor de herramientas MCP puro — el agente de código que se conecta a él es el único LLM involucrado.

---

## Características Principales

### Fichas de Símbolo + Presupuesto Determinista de Tokens

- El código fuente nunca se envía completo. Cada tipo o función de primer nivel se indexa como una **ficha de símbolo**: archivo, capa, anotaciones, firmas de miembros — sin cuerpos.
- Los payloads miden **91,6% menos bytes** que el archivo completo (medido sobre este repositorio).
- Cada respuesta de `get_project_dna` está limitada por `PHANES_CONTEXT_BUDGET` (800 tokens por defecto).
- Si no entra, se aplica una escalera de podado fija y la respuesta declara qué escalón se usó.

### Grafo de Dependencias Semánticas

- 6 tipos de aristas con confianza: `injects` (1.0), `extends`/`implements` (1.0), `exposes` (1.0), `persists` (0.95), `uses` (0.9).
- **Resolución acotada por imports**: solo los símbolos del mismo archivo, mismo paquete, o importados explícitamente generan aristas. Comentarios y strings nunca producen falsos positivos.
- 33 aristas en 15.5ms vs 641 en 3.79s con el viejo resolvedor por regex.

### Parseo Multi-Stack

| Lenguaje | Motor | Qué extrae |
|---|---|---|
| **Java** | `go-tree-sitter` | Clases, interfaces, records, enums, métodos, campos, anotaciones, constructores, supertipos, clasificación de capas |
| **Go** | `go/parser` nativo | Structs, interfaces, funciones, métodos (con receiver), tipos de campos, imports |
| **Python** | `go-tree-sitter` | Clases, funciones, heurísticas de capa |
| **TypeScript / JS** | `go-tree-sitter` | Clases, funciones, comentarios JSDoc |

### Filtro Caveman de Prosa

Elimina cortesías, hedging, conectores y artículos innecesarios de la prosa arquitectónica (reglas, mensajes de violación), reduciendo esas cadenas hasta un 65%. Apunta al lenguaje natural — la reducción de código viene de las fichas de símbolo.

### Estimador Determinista de Tokens

Usa `max(ceil(runes/4), words)` — estable, reproducible, independiente de cualquier tokenizador externo.

### Integración con Git Hooks

Instala hooks pre-commit y pre-push (`phanes-dna hooks install`) para bloquear violaciones arquitectónicas en milisegundos. Valida mensajes de commit contra Conventional Commits.

Los hooks son **fail-closed**: bloquean por defecto y la decisión nunca depende de una variable de entorno que un agente de IA pueda desactivar. Ejecutan anillos de calidad según el stack — para Go: `gofmt`, `go vet`, `go build`, `go test` (pre-push agrega `-race`) — y se saltean limpiamente cuando no hay `go.mod`. Las violaciones de capas bloquean con tolerancia cero; los hallazgos de code-health se reportan como advertencias y su techo lo controla el trinquete de CI. Existe un bypass de única vez con `PHANES_ALLOW_UNSAFE_COMMIT=1`, que queda registrado en `.phanes/bypass.log`.

### Anillos de calidad

Los gates están ordenados por costo: los baratos corren en cada commit y los caros solo donde el costo se amortiza.

| Anillo | Gate | pre-commit | pre-push | CI |
|---|---|---|---|---|
| 1 | `gofmt`, `go vet`, `go build` | ✅ | ✅ | ✅ |
| 2 | `go test` (`-race` en push/CI) | ✅ | ✅ | ✅ |
| 3 | Violaciones de capas (tolerancia cero) | ✅ | ✅ | ✅ |
| 3 | Code health (trinquete) | aviso | aviso | ✅ |
| 4 | Cobertura: trinquete total + cobertura del diff | — | ✅ | ✅ |
| 5 | Pruebas de mutación, acotadas al diff | — | ✅ | ✅ |
| 6 | Fuzzing de invariantes | semillas | semillas | ✅ |

**Trinquetes, no objetivos.** La deuda existente se acepta como techo y solo puede bajar; queda registrada en `.phanes/quality-baseline.env`. Un gate que falla el día uno termina desactivado o con los umbrales bajados en silencio; un trinquete se respeta.

**Anillo 4 y anillo 5** responden preguntas distintas y ninguno reemplaza al otro:

- El anillo 4 (cobertura) pregunta *¿existen tests para este cambio?* El chequeo por archivo importa porque el porcentaje agregado del diff se diluye: una función de 8 sentencias sin tests dentro de un diff de 178 sentencias todavía puntúa 92%.
- El anillo 5 (mutación) pregunta *¿esos tests se darían cuenta si cambiara el comportamiento?* Muta el código y exige que la suite falle. Un mutante que sobrevive es un cambio que ningún test detecta — el modo de falla típico de un test escrito por el mismo autor que el código.
- El anillo 5 **no puede** detectar código sin tests: el motor es coverage-guided, así que los mutantes sobre líneas sin cobertura se saltean y nunca pueden sobrevivir. Ese hueco lo cubre exactamente el anillo 4.

El anillo 5 requiere el motor de mutación, con versión fijada porque es pre-1.0:

```bash
go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0
```

Ambos gates se saltean limpiamente cuando falta su herramienta o `go.mod`, así que un clon nuevo nunca queda bloqueado por una dependencia opcional ausente.

**El anillo 6 (fuzzing)** enuncia invariantes en lugar de ejemplos: el techo de tokens nunca se excede para ninguna entrada, la escalera de prune es monótona, y una ruta del sandbox nunca escapa de la raíz del proyecto. Los targets de fuzz funcionan además como tests unitarios comunes sobre su corpus semilla, así que un invariante violado hace fallar `go test` incluso sin `-fuzz`; CI además dedica un tiempo acotado a buscar nuevos contraejemplos.

Medido en `internal/dna`, las propiedades y los tests dirigidos no son intercambiables. Agregar seis property tests movió la eficacia de mutación de 69.41% a 70.35%. Agregar aserciones dirigidas la llevó a 86.71%. Un mutante puede cambiar el comportamiento interno sin violar el invariante, así que las propiedades no lo detectan: ellas cuidan garantías de contrato sobre un espacio de entradas, mientras los tests dirigidos cuidan el comportamiento de cada rama.

### Telepatía Predictiva de Contexto

Cuando el watcher detecta cambios, re-indexa el archivo afectado y pre-calienta un bundle de contexto predictivo. Los agentes MCP pueden leerlo al instante a través de un recurso dedicado.

### Setup MCP en Un Comando

`phanes-dna setup` configura automáticamente MCP stdio para **Claude Desktop**, **Cursor**, **Antigravity**, **OpenCode**, **Amazon Q Developer** y **Kiro**.

---

## Guía Rápida

### Instalación Recomendada

**macOS / Linux**

```bash
curl -fsSL https://raw.githubusercontent.com/arleyS3/phanes-dna/main/scripts/install.sh | bash
```

**Windows (PowerShell)**

```powershell
irm https://raw.githubusercontent.com/arleyS3/phanes-dna/main/scripts/install.ps1 | iex
```

### Compilar desde Código Fuente

Requiere **Go 1.25+**:

```bash
git clone https://github.com/arleyS3/phanes-dna.git
cd phanes-dna
go build -o phanes-dna ./cmd/phanes-dna
```

### Primer Uso

```bash
# Ejecutar diagnósticos de salud
phanes-dna doctor

# Analizar el proyecto
phanes-dna analyze .

# Revisar violaciones arquitectónicas
phanes-dna review
```

---

## Interfaz Interactiva de Terminal (TUI)

Ejecutá `phanes-dna` sin argumentos para abrir el menú interactivo:

```bash
phanes-dna
```

---

## Referencia de Comandos CLI

| Comando | Descripción |
|---|---|
| `phanes-dna` | Abre la interfaz de menú interactivo |
| `phanes-dna analyze [ruta]` | Escanea e indexa archivos en la base SQLite local y construye el grafo semántico |
| `phanes-dna serve` | Inicia el servidor MCP stdio para agentes de IA (incluye file watcher) |
| `phanes-dna watch [ruta]` | Inicia el watcher de archivos con pre-calentamiento predictivo de contexto |
| `phanes-dna review [--strict] [--ci] [--dry-run]` | Evalúa el cumplimiento arquitectónico; `--dry-run` informa hallazgos sin una salida bloqueante |
| `phanes-dna test-rules [ruta]` | Ejecuta fixtures YAML aislados de reglas arquitectónicas (por defecto: `.phanes/rules_test.yaml`) |
| `phanes-dna graph` | Genera diagrama Mermaid de arquitectura en `PHANES_ARCHITECTURE.md` |
| `phanes-dna setup [agente]` | Autoconfigura MCP para asistentes de IA |
| `phanes-dna setup-rules` | Cuestionario interactivo para generar `PHANES_RULES.md` |
| `phanes-dna hooks install\|uninstall [tipo]` | Instala o remueve hooks de Git (pre-commit, commit-msg, pre-push, post-commit) |
| `phanes-dna review-commit <archivo>` | Valida un mensaje de commit contra las convenciones del proyecto |
| `phanes-dna review-commit-sha <sha>` | Valida un commit existente por su SHA |
| `phanes-dna create-checkpoint <nombre>` | Guarda una instantánea (checkpoint) del grafo de dependencias actual |
| `phanes-dna restore-checkpoint <nombre>` | Restaura el grafo de dependencias desde un checkpoint guardado |
| `phanes-dna list-checkpoints` | Lista todos los checkpoints de dependencias del proyecto guardados |
| `phanes-dna review-degradation` | Compara la arquitectura y los ciclos actuales con el último checkpoint |
| `phanes-dna heatmap` | Muestra los cambios de dependencias y su frecuencia de modificación en el tiempo |
| `phanes-dna doctor` | Ejecuta diagnósticos de salud del entorno |
| `phanes-dna version` | Muestra la versión del binario |

---

## Integración MCP

### Configuración Automática

```bash
phanes-dna setup
```

Seleccioná tu agente del menú interactivo. Reiniciá el agente para que descubra las herramientas.

### Configuración Manual

Agregá esto a la configuración MCP de tu agente:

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

### Herramientas MCP Disponibles

| Herramienta | Descripción |
|---|---|
| `get_project_dna(query)` | Búsqueda por keywords sobre fichas de símbolo indexadas, con techo duro de tokens |
| `review_architecture()` | Devuelve violaciones de capa, problemas de code health, breaches de naming |
| `setup_project_rules(markdown)` | Escribe/actualiza `PHANES_RULES.md` y sincroniza reglas en SQLite |
| `get_callers(symbol)` | Recorre el grafo semántico hacia arriba (quién llama/usar este símbolo) |
| `get_callees(symbol)` | Recorre el grafo semántico hacia abajo (qué usa este símbolo) |
| `get_impact_radius(symbol, niveles)` | Traza callers transitivos (radio de explosión) hasta N niveles |
| `validate_code(ruta, contenido)` | Valida imports propuestos contra restricciones + compilación en sandbox |
| `get_context_telepathy(archivo)` | Obtiene el bundle de contexto predictivo pre-calentado |

---

## Variables de Entorno

| Variable | Default | Descripción |
|---|---|---|
| `PHANES_DB_PATH` | `phanes.db` | Ruta a la base de datos SQLite |
| `PHANES_CONTEXT_BUDGET` | `800` | Techo duro de tokens para respuestas de `get_project_dna` |
| `PHANES_WATCHER_MODE` | `fsnotify` (auto-detecta watchman) | Modo del file watcher: `fsnotify`, `watchman` o `git` |
| `PHANES_ALLOW_UNSAFE_COMMIT` | sin definir | Poné `1` para saltear por única vez un gate de hook que falla. Cada bypass se registra en `.phanes/bypass.log`, y CI sigue rechazando la violación. |

---

## Configuración, Observabilidad y Fixtures de Reglas

Creá `.phanes/config.yaml` en la raíz del proyecto para configurar el análisis y MCP. Las variables de entorno tienen prioridad sobre el archivo para conservar compatibilidad en despliegues.

```yaml
analysis:
  exclude_patterns: ["*_test.go", "vendor/"]
  parallel_workers: 4
rules:
  strict_mode: true
  custom_rules_path: "./custom-rules/" # Archivos Markdown; los posteriores pisan reglas base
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
  listen_addr: "127.0.0.1:9464" # se deshabilita si se omite
```

Con `observability.listen_addr`, `serve` expone `GET /healthz` para balanceadores y `GET /metrics` en formato Prometheus. Cada herramienta MCP genera spans OpenTelemetry mediante el provider global del proceso; conectá el exporter/provider preferido en el host cuando se requiera exportar trazas.

Los fixtures ejecutan la auditoría de imports de producción en SQLite aislado:

```yaml
# .phanes/rules_test.yaml
- name: "Repository should not depend on UI"
  code: |
    class Repo { void save() { new UI().alert(); } }
  should_fail: true
```

Usá `source_layer`, `target_layer` y `target_symbol` cuando el nombre del caso no permita inferirlos. Ejecutá los fixtures con `phanes-dna test-rules`.

## Arquitectura

```
phanes-dna analyze
  │
  ├── filepath.Walk
  │     └── Registry.GetAnalyzer(path) → Analyzer.AnalyzeFile(path) → SourceFile
  │           ├── store.InsertSourceFile()
  │           ├── store.InsertASTNode()
  │           └── store.InsertChunk()     ← fichas de símbolo
  │
  └── store.BuildSemanticGraph()
        └── resolución import-scoped → tabla dependencies

phanes-dna serve
  ├── watcher (fsnotify en background, re-indexado incremental)
  └── mcp.ServeStdio()
        └── El agente llama herramientas MCP → handlers → store → budget-fitting → respuesta

Paquetes internos:
  analyzer/     → Parseo AST multi-stack (tree-sitter + go/parser)
  dna/          → Modelos de dominio, fichas de símbolo, compresión Caveman, budget de tokens
  doctor/       → Diagnósticos de salud del entorno
  generator/    → Scaffolding de código siguiendo convenciones del proyecto
  githooks/     → Instalación y validación de hooks de Git
  mcp/          → Servidor MCP stdio con gobernanza de presupuesto de tokens
  setup/        → Instalador de configuración de agentes y generación de reglas
  store/        → Persistencia SQLite, grafo semántico, similitud vectorial, code health
  tui/          → Interfaz de terminal interactiva
  watcher/      → File watcher con fsnotify y re-indexado incremental con debounce
```

---

## Licencia

Distribuido bajo la [Licencia MIT](LICENSE).
