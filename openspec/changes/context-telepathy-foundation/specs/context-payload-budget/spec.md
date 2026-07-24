# Context Payload Budget Specification

## Purpose

Replace whole-file context payloads with symbol-level cards and enforce a deterministic token ceiling on every context response, so an agent receives signatures and architecture facts instead of complete source files.

## Requirements

### Requirement: Deterministic Token Estimation

The system MUST provide `dna.EstimateTokens(s string) int` that returns `max(ceil(len(s)/4), wordCount(s))`. The function MUST be pure and deterministic, and MUST return 0 for empty input.

#### Scenario: Same input yields same estimate

- GIVEN any string `s`
- WHEN `EstimateTokens(s)` is called twice
- THEN both calls MUST return the identical value

#### Scenario: Symbol-dense text is not underestimated

- GIVEN the string `"a b c d e f g h"` (8 words, 15 chars)
- WHEN `EstimateTokens` is called
- THEN the result MUST be 8, because the word count exceeds `ceil(15/4)`

#### Scenario: Empty input

- GIVEN an empty string
- WHEN `EstimateTokens` is called
- THEN the result MUST be 0

### Requirement: Symbol Card Extraction

The system MUST provide `dna.CardsFromFile(sf *dna.SourceFile) []SymbolCard` that produces one card per top-level type (`class`, `struct_or_interface`) and one card per free function, attaching methods and fields to their enclosing type by line position.

#### Scenario: Java class with annotated members

- GIVEN a `SourceFile` with a `class` node `OrderService` annotated `@Service`, a `field` node `repo` of type `OrderRepository` annotated `@Autowired`, and a `method` node `save`
- WHEN `CardsFromFile` runs
- THEN exactly one card is returned for `OrderService`
- AND its annotations include `@Service`
- AND its members include the field `repo` and the method `save`

#### Scenario: Member attributed to the nearest preceding type

- GIVEN a file containing type `A` at line 10, type `B` at line 50, and a method at line 60
- WHEN `CardsFromFile` runs
- THEN the method MUST be attached to `B`, not to `A`

#### Scenario: Go file with free functions

- GIVEN a Go `SourceFile` with a `struct_or_interface` node and two `function` nodes not prefixed `Method:`
- WHEN `CardsFromFile` runs
- THEN the struct yields one card
- AND each free function yields its own card

#### Scenario: Imports and packages are not cards

- GIVEN a `SourceFile` containing `import` and `package` nodes
- WHEN `CardsFromFile` runs
- THEN no card is produced for those node types

### Requirement: Canonical Card Format

`dna.PackCards` MUST emit a line-oriented canonical format: `F:<path>|<layer>` for file headers, `C:<name>` for types, `@...` for type-level annotations, ` m:<name>(<params>):<returns>` for methods, ` x:<type> <name>` for fields. Output MUST NOT contain method bodies or raw source lines. Ordering MUST be stable across runs.

#### Scenario: Format contains signatures, not bodies

- GIVEN a card for `OrderService` with method `save(Order):Order`
- WHEN `PackCards` runs
- THEN the output contains the line ` m:save(Order):Order`
- AND the output contains no statement text from the method body

#### Scenario: Stable ordering

- GIVEN the same slice of cards in the same order
- WHEN `PackCards` is called twice
- THEN both outputs MUST be byte-identical

### Requirement: Deterministic Prune Ladder

`dna.FitBudget(cardText string, budget int) BudgetResult` MUST apply prune stages in the fixed order `StageFull`, `StageNoFields`, `StageNoMemberAnnotations`, `StageSignaturesOnly`, `StageHeadersOnly`, `StageNamesOnly`, and MUST hard-truncate by whole lines with the single-rune `dna.PruneMarker` appended if the last stage still exceeds the budget. The marker is one rune (one estimated token) so the ceiling holds even at a budget of 1; the applied stage and truncation flag are reported through `BudgetResult` rather than spent as payload text. The result MUST report the applied stage and the estimated token count.

#### Scenario: Text already fits

- GIVEN card text estimated at 50 tokens and a budget of 800
- WHEN `FitBudget` runs
- THEN the returned text equals the input
- AND the reported stage is `StageFull`

#### Scenario: Fields dropped first

- GIVEN card text that fits only after removing ` x:` lines
- WHEN `FitBudget` runs
- THEN the output MUST contain no ` x:` lines
- AND the output MUST still contain its ` m:` lines
- AND the reported stage is `StageNoFields`

#### Scenario: Budget is never exceeded

- GIVEN any card text and any budget greater than 0
- WHEN `FitBudget` runs
- THEN `EstimateTokens(result.Text)` MUST be less than or equal to the budget

#### Scenario: Hard truncation is reported

- GIVEN card text whose `StageNamesOnly` form still exceeds the budget
- WHEN `FitBudget` runs
- THEN the output MUST end with the `…[PRUNED]` marker
- AND `result.Truncated` MUST be true

#### Scenario: Deterministic under repetition

- GIVEN identical card text and identical budget
- WHEN `FitBudget` is called twice
- THEN both results MUST be byte-identical

### Requirement: Symbol-Level Indexing

`analyze` MUST store one `chunks` row per top-level symbol containing that symbol's packed card, and MUST NOT store whole-file source as chunk content.

#### Scenario: One chunk per symbol

- GIVEN a source file with three top-level types
- WHEN `analyze` indexes it
- THEN three `chunks` rows are written for that file
- AND each row's content starts with an `F:` header line

#### Scenario: No raw file content persisted as a chunk

- GIVEN any indexed source file
- WHEN its chunk rows are read
- THEN no row content equals the raw file text

### Requirement: Budget Enforcement in get_project_dna

`get_project_dna` MUST pass its assembled context through `FitBudget` using the budget from `PHANES_CONTEXT_BUDGET`, defaulting to 800 tokens when unset or invalid, and MUST report the applied prune stage in the response.

#### Scenario: Response respects the configured budget

- GIVEN `PHANES_CONTEXT_BUDGET=200` and matches large enough to exceed it
- WHEN an agent calls `get_project_dna`
- THEN the returned text MUST be within 200 estimated tokens

#### Scenario: Invalid budget falls back to the default

- GIVEN `PHANES_CONTEXT_BUDGET="abc"`
- WHEN `get_project_dna` runs
- THEN the system MUST apply the 800-token default without erroring

#### Scenario: Prune disclosure

- GIVEN a response that required pruning below `StageFull`
- WHEN the result is returned
- THEN it MUST state which stage was applied, so the agent knows detail was withheld
