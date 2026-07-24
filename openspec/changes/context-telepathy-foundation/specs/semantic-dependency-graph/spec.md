# Semantic Dependency Graph Specification

## Purpose

Replace full-text regex reference scanning with import-scoped, annotation-aware resolution, producing typed dependency edges (`injects`, `extends`, `implements`, `exposes`, `persists`, `uses`, `calls`) with confidence values, stored in the existing `dependencies` table.

## Requirements

### Requirement: Import-Scoped Reference Resolution

`Store.BuildSemanticGraph(ctx, projectID)` MUST resolve a type reference to a project symbol only when the referencing file imports that symbol or declares it in the same package/directory. References MUST be derived from indexed AST data (field types, parameter types, return types, supertypes), never from scanning raw file lines.

#### Scenario: Comment mention creates no edge

- GIVEN class `A` whose only mention of `B` is inside a comment or string literal
- WHEN `BuildSemanticGraph` runs
- THEN no edge from `A` to `B` is created

#### Scenario: Unimported same-named type creates no edge

- GIVEN class `A` referencing type `Order` and a project class `Order` in a package `A` does not import
- WHEN `BuildSemanticGraph` runs
- THEN no edge from `A` to that `Order` is created

#### Scenario: Same-package reference resolves without an import

- GIVEN classes `A` and `B` declared in the same package
- AND `A` has a field of type `B`
- WHEN `BuildSemanticGraph` runs
- THEN an edge from `A` to `B` MUST exist

### Requirement: Enclosing Type Attribution

Edges originating from a member (field, parameter, method) MUST be attributed to the last type node in the same file whose `start_line` is less than or equal to the member's `start_line`.

#### Scenario: Second type in a file owns its own members

- GIVEN a file with type `A` at line 5 and type `B` at line 40
- AND a field of type `Dep` at line 45
- WHEN `BuildSemanticGraph` runs
- THEN the edge source MUST be `B`

#### Scenario: Member before any type declaration

- GIVEN a member node positioned before any type node in the file
- WHEN `BuildSemanticGraph` runs
- THEN no edge is created for that member and no error is returned

### Requirement: Semantic Edge Types

The system MUST classify edges as follows: `injects` for `@Autowired`/`@Inject` members and for members of `@Service`/`@Component`/`@Controller`/`@RestController`/`@Repository` classes; `extends`/`implements` for supertypes; `exposes` for a `@RestController`/`@Controller` class to its `@*Mapping` methods; `persists` when the target type is annotated `@Repository` or `@Entity`; `uses` for other resolvable type references. Precedence when several rules match one edge is `injects` > `exposes` > `persists` > `uses`.

Call-site edges (`calls`) are NOT produced by this change: indexed AST data holds declarations only, and fabricating call edges from text is exactly the failure mode being retired. `calls` is deferred to the phase that re-parses bodies.

#### Scenario: Autowired field yields injects

- GIVEN class `OrderController` annotated `@RestController` with field `OrderService svc` annotated `@Autowired`
- WHEN `BuildSemanticGraph` runs
- THEN an edge `OrderController → OrderService` with `dep_type='injects'` MUST exist

#### Scenario: Constructor injection yields injects

- GIVEN class `OrderService` annotated `@Service` with a constructor parameter of type `OrderRepository`
- WHEN `BuildSemanticGraph` runs
- THEN an edge `OrderService → OrderRepository` with `dep_type='injects'` MUST exist

#### Scenario: Repository target yields persists

- GIVEN a resolvable reference whose target class is annotated `@Repository`
- WHEN `BuildSemanticGraph` runs
- THEN the edge `dep_type` MUST be `persists`

#### Scenario: Plain type reference yields uses

- GIVEN class `A` with a method returning project type `B`, where neither injection nor persistence annotations apply
- WHEN `BuildSemanticGraph` runs
- THEN an edge `A → B` with `dep_type='uses'` MUST exist

#### Scenario: Supertypes are typed edges

- GIVEN `class A extends Base implements Marker` with both types indexed and imported
- WHEN `BuildSemanticGraph` runs
- THEN an `extends` edge to `Base` and an `implements` edge to `Marker` MUST exist

### Requirement: Edge Confidence

The `dependencies` table MUST carry a `confidence REAL NOT NULL DEFAULT 1.0` column populated per edge type: 1.0 for `injects`/`extends`/`implements`/`exposes`, 0.95 for `persists`, 0.9 for `uses`.

#### Scenario: Migration is additive

- GIVEN an existing database created under schema version 1 with dependency rows
- WHEN the store opens and migrates
- THEN the `confidence` column exists
- AND pre-existing rows report `confidence = 1.0`

#### Scenario: Confidence recorded per type

- GIVEN a `uses` edge and an `injects` edge produced in the same run
- WHEN the rows are read
- THEN the `uses` row reports 0.9 and the `injects` row reports 1.0

### Requirement: Idempotent Rebuild

`BuildSemanticGraph` MUST clear the project's existing dependency rows before inserting, so repeated runs converge to the same edge set without duplicates.

#### Scenario: Running twice yields one edge set

- GIVEN a project already graphed
- WHEN `BuildSemanticGraph` runs a second time with unchanged sources
- THEN the edge count MUST be unchanged

### Requirement: Retirement of the Regex Scanner

`Store.ResolveDependencies` MUST be removed, and `analyze` MUST call `BuildSemanticGraph` instead.

#### Scenario: analyze uses the semantic builder

- GIVEN a project directory
- WHEN `analyze` completes
- THEN dependency rows MUST carry semantic `dep_type` values
- AND no code path performs a per-definition regex scan over file lines

### Requirement: Analyzer Signature Enrichment

Java and Go analyzers MUST attach `param`, `returns`, `field_type`, `extends`, and `implements` child nodes to their AST nodes, persisted through the existing `ast_nodes.annotations_json` column, without breaking existing annotation reads.

#### Scenario: Java method exposes parameters and return type

- GIVEN a Java method `public Optional<Order> findById(Long id)`
- WHEN the file is analyzed
- THEN the method node has a `param` child naming type `Long`
- AND a `returns` child naming `Optional<Order>`

#### Scenario: Java field exposes its declared type

- GIVEN a Java field `private OrderRepository repo;`
- WHEN the file is analyzed
- THEN the field node has a `field_type` child with name `OrderRepository`

#### Scenario: Go method receiver and signature captured

- GIVEN a Go method `func (s *Store) GetCallers(ctx context.Context, symbol string) ([]string, error)`
- WHEN the file is analyzed
- THEN the function node has `param` children for its parameter types
- AND a `returns` child describing its results

#### Scenario: Existing annotation readers keep working

- GIVEN a Java class annotated `@Service` analyzed after enrichment
- WHEN `annotations_json` is read by existing code paths
- THEN the `@Service` annotation child MUST still be present and parseable
