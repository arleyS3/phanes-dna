# Code Health Audit Specification

## Purpose

Detect spaghetti-code smells — long functions, God Objects, excessive nesting, and long parameter lists — using indexed `ast_nodes`/`source_files` data, surfaced through the same `review_architecture` pass as layer violations.

## Requirements

### Requirement: Function Length Detection

The system MUST flag any function/method whose line span exceeds `max_function_lines` (from `PHANES_RULES.md` Section 4, default 50) as a `dna.Violation` with `Rule="code-health-long-function"`.

#### Scenario: Function exceeds threshold

- GIVEN an indexed function node spanning 80 lines and `max_function_lines=50`
- WHEN `AuditCodeHealth` runs
- THEN a `Violation` is inserted with `Severity="warning"`, `Location` set to `file:start_line`
- AND `Message` states the actual line count and the threshold

#### Scenario: Function within threshold

- GIVEN an indexed function spanning 30 lines and `max_function_lines=50`
- WHEN `AuditCodeHealth` runs
- THEN no violation is inserted for that function

### Requirement: Functions-Per-File Detection (God Object)

The system MUST flag any source file whose count of function/method `ast_nodes` exceeds `max_functions_per_file` (default 20) as `Rule="code-health-god-object"`.

#### Scenario: File exceeds function count

- GIVEN a source file with 35 indexed function nodes and `max_functions_per_file=20`
- WHEN `AuditCodeHealth` runs
- THEN a `Violation` is inserted with `Location` set to the file path
- AND `Message` reports the function count against the threshold

#### Scenario: sqlite.go regression check

- GIVEN `internal/store/sqlite.go` indexed with 35 methods
- WHEN `AuditCodeHealth` runs with default thresholds
- THEN `internal/store/sqlite.go` MUST appear as a `code-health-god-object` violation

### Requirement: Nesting Depth Detection

The system MUST flag any function whose maximum block-nesting depth exceeds `max_nesting_depth` (default 4) as `Rule="code-health-deep-nesting"`.

#### Scenario: Deeply nested function

- GIVEN a function AST with nesting depth 6 and `max_nesting_depth=4`
- WHEN `AuditCodeHealth` runs
- THEN a `Violation` is inserted referencing the function's start line

#### Scenario: Nesting data unavailable

- GIVEN an `ast_nodes` entry without recorded nesting metadata
- WHEN `AuditCodeHealth` runs
- THEN the system MUST skip nesting-depth evaluation for that node without erroring

### Requirement: Parameter Count Detection

The system MUST flag any function whose parameter count exceeds `max_params_per_function` (default 5) as `Rule="code-health-too-many-params"`.

#### Scenario: Function exceeds parameter threshold

- GIVEN a function node with 7 parameters and `max_params_per_function=5`
- WHEN `AuditCodeHealth` runs
- THEN a `Violation` is inserted with `Message` listing the parameter count

#### Scenario: Variadic/receiver params counted consistently

- GIVEN a Go method with a receiver plus 5 declared parameters
- WHEN `AuditCodeHealth` evaluates parameter count
- THEN the receiver MUST NOT be counted as a parameter

### Requirement: Threshold Configuration via PHANES_RULES.md

The system MUST read `max_function_lines`, `max_functions_per_file`, `max_nesting_depth`, and `max_params_per_function` from a "4. Code Health Thresholds" section in `PHANES_RULES.md`, written by `setup_project_rules`.

#### Scenario: Custom thresholds honored

- GIVEN `PHANES_RULES.md` Section 4 sets `max_function_lines=100`
- WHEN `AuditCodeHealth` runs
- THEN a 80-line function MUST NOT be flagged as too long

#### Scenario: Missing section falls back to defaults

- GIVEN `PHANES_RULES.md` has no "Code Health Thresholds" section
- WHEN `AuditCodeHealth` runs
- THEN the system SHOULD apply built-in default thresholds without erroring

### Requirement: Integration into review_architecture

The `review_architecture` MCP tool MUST invoke `AuditCodeHealth` in the same call as existing audits and return code-health violations alongside architecture violations in one response.

#### Scenario: Combined violation output

- GIVEN a project with both a layer-rule violation and a God Object file
- WHEN an agent calls `review_architecture`
- THEN the response MUST include both violation types without requiring a separate tool call

#### Scenario: Code-health audit failure does not block architecture results

- GIVEN `AuditCodeHealth` encounters an unexpected query error
- WHEN `review_architecture` runs
- THEN existing architecture-violation results MUST still be returned
- AND the error SHOULD be surfaced rather than silently discarded
