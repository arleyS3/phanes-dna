package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// Semantic dependency edge types. Unlike the retired regex resolver's flat
// uses/calls pair, these describe WHAT the relationship is, so consumers can
// prune the graph by relationship kind instead of by name similarity.
const (
	DepInjects    = "injects"
	DepExtends    = "extends"
	DepImplements = "implements"
	DepExposes    = "exposes"
	DepPersists   = "persists"
	DepUses       = "uses"
)

// depConfidence is the per-type confidence recorded on each edge.
var depConfidence = map[string]float64{
	DepInjects:    1.0,
	DepExtends:    1.0,
	DepImplements: 1.0,
	DepExposes:    1.0,
	DepPersists:   0.95,
	DepUses:       0.9,
}

// depPrecedence resolves which relationship wins when several rules match the
// same (source, target) pair. Lower is stronger.
var depPrecedence = map[string]int{
	DepInjects:    0,
	DepExtends:    1,
	DepImplements: 2,
	DepExposes:    3,
	DepPersists:   4,
	DepUses:       5,
}

// Framework semantics. These are what make the graph domain-aware: an @Autowired
// field is dependency injection, not "a word that appears in two files".
var (
	componentAnnotations = map[string]bool{
		"Service": true, "Component": true, "Controller": true,
		"RestController": true, "Repository": true, "Configuration": true,
	}
	injectionAnnotations = map[string]bool{
		"Autowired": true, "Inject": true, "Resource": true,
	}
	persistenceAnnotations = map[string]bool{
		"Repository": true, "Entity": true, "Document": true, "Table": true,
	}
	endpointAnnotations = map[string]bool{
		"RestController": true, "Controller": true,
	}
)

// typeNodeTypes are AST node types that declare a referenceable symbol.
var typeNodeTypes = map[string]bool{
	"class":               true,
	"interface":           true,
	"enum":                true,
	"record":              true,
	"struct_or_interface": true,
}

// memberNodeTypes are AST node types whose type references are attributed to
// their enclosing type.
var memberNodeTypes = map[string]bool{
	"field":       true,
	"method":      true,
	"constructor": true,
	"function":    true,
}

type graphNode struct {
	id       int64
	fileID   int64
	nodeType string
	name     string
	line     int
	children []dna.ASTNode
}

type graphFile struct {
	id      int64
	relPath string
	dir     string
	pkg     string
	imports []string
	nodes   []*graphNode
	types   []*graphNode
}

type edgeKey struct {
	src int64
	tgt int64
}

// BuildSemanticGraph rebuilds the project's dependency edges from indexed AST
// data only — declared types, parameter types, return types and supertypes — and
// resolves every reference through the referencing file's own imports or package.
//
// It replaces ResolveDependencies, which compiled one regex per definition and
// scanned every line of every file, so comments and string literals produced
// edges and cost O(defs × files × lines).
func (s *Store) BuildSemanticGraph(ctx context.Context, projectID int64) error {
	files, err := s.loadGraphFiles(ctx, projectID)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}

	if err := s.loadGraphNodes(ctx, projectID, files); err != nil {
		return err
	}

	typeIndex := buildTypeIndex(files)
	fileOfNode := make(map[int64]*graphFile)
	for _, f := range files {
		for _, n := range f.types {
			fileOfNode[n.id] = f
		}
	}

	edges := make(map[edgeKey]string)
	orderedKeys := make([]edgeKey, 0)

	addEdge := func(src, tgt int64, depType string) {
		if src == 0 || tgt == 0 || src == tgt {
			return
		}
		key := edgeKey{src: src, tgt: tgt}
		existing, seen := edges[key]
		if !seen {
			edges[key] = depType
			orderedKeys = append(orderedKeys, key)
			return
		}
		if depPrecedence[depType] < depPrecedence[existing] {
			edges[key] = depType
		}
	}

	for _, f := range files {
		for _, typeNode := range f.types {
			// Supertypes.
			for _, ref := range childNames(typeNode, dna.ChildExtends) {
				for _, tgt := range resolveRefs(ref, f, typeIndex, fileOfNode) {
					addEdge(typeNode.id, tgt.id, DepExtends)
				}
			}
			for _, ref := range childNames(typeNode, dna.ChildImplements) {
				for _, tgt := range resolveRefs(ref, f, typeIndex, fileOfNode) {
					addEdge(typeNode.id, tgt.id, DepImplements)
				}
			}

			// Go struct field types live on the type node itself.
			for _, ref := range childNames(typeNode, dna.ChildFieldType) {
				for _, tgt := range resolveRefs(ref, f, typeIndex, fileOfNode) {
					addEdge(typeNode.id, tgt.id, classifyEdge(typeNode, typeNode, tgt))
				}
			}
		}

		for _, node := range f.nodes {
			if !memberNodeTypes[node.nodeType] {
				continue
			}

			owner := enclosingType(f.types, node)
			if owner == nil {
				continue // member declared before any type: nothing to attribute to
			}

			// Controllers expose their mapped endpoints.
			if hasAnnotationIn(owner, endpointAnnotations) && isEndpoint(node) {
				addEdge(owner.id, node.id, DepExposes)
			}

			for _, ref := range memberTypeRefs(node) {
				for _, tgt := range resolveRefs(ref, f, typeIndex, fileOfNode) {
					addEdge(owner.id, tgt.id, classifyEdge(node, owner, tgt))
				}
			}
		}
	}

	return s.persistEdges(ctx, projectID, orderedKeys, edges)
}

// classifyEdge applies the framework semantics: explicit injection annotations
// first, then structural injection (fields and constructor parameters of a Spring
// component), then persistence targets, then a plain type reference.
func classifyEdge(member, owner, target *graphNode) string {
	if hasAnnotationIn(member, injectionAnnotations) {
		return DepInjects
	}
	if hasAnnotationIn(owner, componentAnnotations) &&
		(member.nodeType == "field" || member.nodeType == "constructor") {
		return DepInjects
	}
	if hasAnnotationIn(target, persistenceAnnotations) {
		return DepPersists
	}
	return DepUses
}

// memberTypeRefs returns every type reference a member declares.
func memberTypeRefs(node *graphNode) []string {
	refs := childNames(node, dna.ChildFieldType)
	refs = append(refs, childNames(node, dna.ChildParam)...)
	refs = append(refs, childNames(node, dna.ChildReturns)...)
	return refs
}

// isEndpoint reports whether a member is annotated as an HTTP endpoint.
func isEndpoint(node *graphNode) bool {
	for _, c := range node.children {
		if c.Type == dna.ChildAnnotation && strings.HasSuffix(c.Name, "Mapping") {
			return true
		}
	}
	return false
}

func hasAnnotationIn(node *graphNode, set map[string]bool) bool {
	if node == nil {
		return false
	}
	for _, c := range node.children {
		if c.Type == dna.ChildAnnotation && set[strings.TrimPrefix(c.Name, "@")] {
			return true
		}
	}
	return false
}

func childNames(node *graphNode, childType string) []string {
	var out []string
	for _, c := range node.children {
		if c.Type == childType && c.Name != "" {
			out = append(out, c.Name)
		}
	}
	return out
}

// enclosingType returns the last type declared at or before the member's line.
// The retired resolver took the FIRST matching row and broke out of the loop,
// which made attribution depend on row ordering.
func enclosingType(types []*graphNode, member *graphNode) *graphNode {
	var best *graphNode
	for _, t := range types {
		if t.id == member.id {
			continue
		}
		if t.line <= member.line && (best == nil || t.line >= best.line) {
			best = t
		}
	}
	return best
}

// resolveRefs resolves a declared type expression to project symbols visible from
// the referencing file. A reference may mention several types (generics, multiple
// Go results), so every identifier in the expression is considered.
func resolveRefs(ref string, from *graphFile, index map[string][]*graphNode, fileOf map[int64]*graphFile) []*graphNode {
	var out []*graphNode
	seen := make(map[int64]bool)

	for _, candidate := range typeIdentifiers(ref) {
		for _, node := range index[candidate] {
			if seen[node.id] {
				continue
			}
			target := fileOf[node.id]
			if target == nil || !visibleFrom(from, target, node.name) {
				continue
			}
			seen[node.id] = true
			out = append(out, node)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].id < out[j].id })
	return out
}

// visibleFrom reports whether a symbol declared in target is reachable from the
// referencing file: same file, same package, or explicitly imported.
func visibleFrom(from, target *graphFile, symbol string) bool {
	if from.id == target.id {
		return true
	}
	if from.pkg != "" && from.pkg == target.pkg {
		return true
	}
	if from.dir == target.dir {
		return true
	}

	for _, imp := range from.imports {
		// Java: exact class import or on-demand package import.
		if target.pkg != "" {
			if imp == target.pkg+"."+symbol || imp == target.pkg+".*" {
				return true
			}
		}
		// Go: the import path ends with the target's package directory.
		if base := filepath.Base(target.dir); base != "." && base != "" {
			if imp == base || strings.HasSuffix(imp, "/"+base) {
				return true
			}
		}
	}
	return false
}

// typeIdentifiers splits a declared type expression into candidate simple names.
// "Optional<Order>" yields Optional and Order; "[]string,error" yields string and
// error; "*sql.DB" yields DB.
func typeIdentifiers(ref string) []string {
	replacer := func(r rune) rune {
		switch r {
		case '<', '>', ',', '[', ']', '*', '(', ')', ' ', '\t', '&', '|', '?':
			return ' '
		}
		return r
	}

	var out []string
	seen := make(map[string]bool)

	for _, token := range strings.Fields(strings.Map(replacer, ref)) {
		if idx := strings.LastIndex(token, "."); idx >= 0 {
			token = token[idx+1:]
		}
		token = strings.TrimSpace(token)
		if token == "" || seen[token] {
			continue
		}
		seen[token] = true
		out = append(out, token)
	}
	return out
}

func buildTypeIndex(files []*graphFile) map[string][]*graphNode {
	index := make(map[string][]*graphNode)
	for _, f := range files {
		for _, n := range f.types {
			if n.name == "" {
				continue
			}
			index[n.name] = append(index[n.name], n)
		}
	}
	return index
}

func (s *Store) loadGraphFiles(ctx context.Context, projectID int64) ([]*graphFile, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, rel_path FROM source_files WHERE project_id = ? ORDER BY id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("query graph files: %w", err)
	}
	defer rows.Close()

	var files []*graphFile
	for rows.Next() {
		var f graphFile
		if err := rows.Scan(&f.id, &f.relPath); err != nil {
			return nil, fmt.Errorf("scan graph file: %w", err)
		}
		f.dir = filepath.Dir(f.relPath)
		files = append(files, &f)
	}
	return files, rows.Err()
}

func (s *Store) loadGraphNodes(ctx context.Context, projectID int64, files []*graphFile) error {
	byID := make(map[int64]*graphFile, len(files))
	for _, f := range files {
		byID[f.id] = f
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.file_id, n.node_type, n.name, n.annotations_json, n.start_line
		FROM ast_nodes n
		JOIN source_files sf ON n.file_id = sf.id
		WHERE sf.project_id = ?
		ORDER BY n.file_id, n.start_line, n.id`, projectID)
	if err != nil {
		return fmt.Errorf("query graph nodes: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			node    graphNode
			annJSON string
		)
		if err := rows.Scan(&node.id, &node.fileID, &node.nodeType, &node.name, &annJSON, &node.line); err != nil {
			return fmt.Errorf("scan graph node: %w", err)
		}

		file := byID[node.fileID]
		if file == nil {
			continue
		}

		if annJSON != "" && annJSON != "null" {
			// Best effort: a node with unreadable child JSON still participates as
			// a symbol, it just contributes no references.
			_ = json.Unmarshal([]byte(annJSON), &node.children)
		}

		switch node.nodeType {
		case "package":
			file.pkg = normalizePackage(node.name)
			continue
		case "import":
			file.imports = append(file.imports, normalizeImport(node.name))
			continue
		}

		stored := node
		file.nodes = append(file.nodes, &stored)
		if typeNodeTypes[node.nodeType] {
			file.types = append(file.types, &stored)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	for _, f := range files {
		if f.pkg == "" {
			f.pkg = f.dir
		}
		sort.SliceStable(f.types, func(i, j int) bool { return f.types[i].line < f.types[j].line })
	}
	return nil
}

// normalizePackage turns "package com.acme.order;" into "com.acme.order".
func normalizePackage(raw string) string {
	out := strings.TrimSpace(raw)
	out = strings.TrimPrefix(out, "package")
	out = strings.TrimSuffix(strings.TrimSpace(out), ";")
	return strings.TrimSpace(out)
}

// normalizeImport turns "import static com.acme.Foo.BAR;" into
// "com.acme.Foo.BAR" and leaves Go import paths untouched.
func normalizeImport(raw string) string {
	out := strings.TrimSpace(raw)
	out = strings.TrimPrefix(out, "import")
	out = strings.TrimSpace(out)
	out = strings.TrimPrefix(out, "static")
	out = strings.TrimSuffix(strings.TrimSpace(out), ";")
	return strings.Trim(strings.TrimSpace(out), `"`)
}

func (s *Store) persistEdges(ctx context.Context, projectID int64, keys []edgeKey, edges map[edgeKey]string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin graph tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Idempotent rebuild: drop this project's edges first.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM dependencies
		WHERE src_node_id IN (
			SELECT id FROM ast_nodes WHERE file_id IN (
				SELECT id FROM source_files WHERE project_id = ?
			)
		)`, projectID); err != nil {
		return fmt.Errorf("clear dependencies: %w", err)
	}

	stmt, err := tx.PrepareContext(ctx,
		`INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type, confidence) VALUES(?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare edge insert: %w", err)
	}
	defer stmt.Close()

	for _, key := range keys {
		depType := edges[key]
		confidence, ok := depConfidence[depType]
		if !ok {
			confidence = 1.0
		}
		if _, err := stmt.ExecContext(ctx, key.src, key.tgt, depType, confidence); err != nil {
			return fmt.Errorf("insert edge: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit graph tx: %w", err)
	}
	return nil
}

// layerOrdinal maps a source_files.layer string to a 0..5 ordinal for the
// structural fingerprint. This follows the design decision to use ordinal
// encoding rather than one-hot to avoid coupling the encoding to project config.
func layerOrdinal(layer string) int {
	switch {
	case strings.Contains(layer, "domain"):
		return 0
	case strings.Contains(layer, "service"), strings.Contains(layer, "application"),
		strings.Contains(layer, "use_case"), strings.Contains(layer, "usecase"):
		return 1
	case strings.Contains(layer, "repository"), strings.Contains(layer, "infrastructure"),
		strings.Contains(layer, "persistence"), strings.Contains(layer, "dal"),
		strings.Contains(layer, "data"):
		return 2
	case strings.Contains(layer, "controller"), strings.Contains(layer, "presentation"),
		strings.Contains(layer, "web"), strings.Contains(layer, "ui"):
		return 3
	case strings.Contains(layer, "common"), strings.Contains(layer, "shared"),
		strings.Contains(layer, "config"), strings.Contains(layer, "util"):
		return 4
	default:
		return 5
	}
}

// structuralNode collects the data needed to compute a 64-dim fingerprint.
type structuralNode struct {
	id          int64
	nodeType    string
	layer       string
	inDegree    int
	outDegree   int
	annotations []string // annotation names without @ prefix
	childCount  int
	paramCount  int
	returnCount int
}

// computeFingerprint produces a deterministic 64-dim float32 vector for a node.
//
// Layout (from design):
//
//	[0]    in_degree / max_degree
//	[1]    out_degree / max_degree
//	[2]    layer ordinal (0..5 / 5)
//	[3..7]   node type one-hot [class, interface, enum, struct_or_interface, function]
//	[8..11]  annotation flags [isService, isRepository, isController, isEntity]
//	[12..14] complexity [param_count/10, return_count/5, member_count/20]
//	[15..63] zero-padded
func computeFingerprint(n *structuralNode, maxIn, maxOut float64) []float32 {
	fp := make([]float32, 64)

	// [0-1] degree
	if maxIn > 0 {
		fp[0] = float32(float64(n.inDegree) / maxIn)
	}
	if maxOut > 0 {
		fp[1] = float32(float64(n.outDegree) / maxOut)
	}

	// [2] layer ordinal
	fp[2] = float32(layerOrdinal(n.layer)) / 5.0

	// [3-7] node type one-hot
	switch n.nodeType {
	case "class":
		fp[3] = 1
	case "interface":
		fp[4] = 1
	case "enum", "record":
		fp[5] = 1
	case "struct_or_interface":
		fp[6] = 1
	case "function":
		fp[7] = 1
	}

	// [8-11] annotation flags — match against known Spring/CDI annotations
	for _, ann := range n.annotations {
		switch ann {
		case "Service", "Component", "Configuration":
			fp[8] = 1 // isService
		case "Repository":
			fp[9] = 1 // isRepository
		case "Controller", "RestController":
			fp[10] = 1 // isController
		case "Entity", "Document", "Table":
			fp[11] = 1 // isEntity
		}
	}

	// [12-14] complexity metrics
	fp[12] = float32(float64(n.paramCount) / 10.0)
	fp[13] = float32(float64(n.returnCount) / 5.0)
	fp[14] = float32(float64(n.childCount) / 20.0)

	return fp
}

// structuralRow holds the raw query data for one AST node so we can collect
// all rows before opening a write transaction.
type structuralRow struct {
	id       int64
	nodeType string
	name     string
	annJSON  string
	layer    string
	inDeg    int
	outDeg   int
}

// BuildStructuralEmbeddings computes a deterministic 64-dim float32 fingerprint
// for every AST node in the project and stores it in node_embeddings.
//
// Each run is idempotent: existing rows are replaced (INSERT OR REPLACE).
func (s *Store) BuildStructuralEmbeddings(ctx context.Context, projectID int64) error {
	// 1. Compute global max in/out degree for normalisation.
	var maxIn, maxOut float64
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE((SELECT MAX(cnt) FROM (SELECT COUNT(*) AS cnt FROM dependencies GROUP BY tgt_node_id)), 0),
			COALESCE((SELECT MAX(cnt) FROM (SELECT COUNT(*) AS cnt FROM dependencies GROUP BY src_node_id)), 0)
	`).Scan(&maxIn, &maxOut)
	if err != nil {
		return fmt.Errorf("max degrees: %w", err)
	}

	// 2. Collect all AST node data into memory first, then close the result set
	//    before opening a write transaction. This prevents Go's connection pool
	//    from opening a new :memory: connection (each connection has its own
	//    private in-memory database).
	rows, err := s.db.QueryContext(ctx, `
		SELECT n.id, n.node_type, n.name, n.annotations_json, sf.layer,
			COALESCE(ind.c, 0) AS in_degree,
			COALESCE(outd.c, 0) AS out_degree
		FROM ast_nodes n
		JOIN source_files sf ON n.file_id = sf.id
		LEFT JOIN (SELECT tgt_node_id, COUNT(*) AS c FROM dependencies GROUP BY tgt_node_id) ind
			ON ind.tgt_node_id = n.id
		LEFT JOIN (SELECT src_node_id, COUNT(*) AS c FROM dependencies GROUP BY src_node_id) outd
			ON outd.src_node_id = n.id
		WHERE sf.project_id = ?
		ORDER BY n.id`, projectID)
	if err != nil {
		return fmt.Errorf("query nodes: %w", err)
	}

	var collected []structuralRow
	for rows.Next() {
		var sr structuralRow
		if err := rows.Scan(&sr.id, &sr.nodeType, &sr.name, &sr.annJSON, &sr.layer, &sr.inDeg, &sr.outDeg); err != nil {
			rows.Close()
			return fmt.Errorf("scan node: %w", err)
		}
		collected = append(collected, sr)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("rows error: %w", err)
	}
	rows.Close()

	// 3. Open a write transaction and upsert embeddings.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx,
		`INSERT OR REPLACE INTO node_embeddings(node_id, embedding) VALUES(?, ?)`)
	if err != nil {
		return fmt.Errorf("prepare upsert: %w", err)
	}
	defer stmt.Close()

	for _, sr := range collected {
		// Parse children from annotations_json to extract annotations and complexity.
		var children []dna.ASTNode
		if sr.annJSON != "" && sr.annJSON != "null" {
			_ = json.Unmarshal([]byte(sr.annJSON), &children)
		}

		sn := &structuralNode{
			id:        sr.id,
			nodeType:  sr.nodeType,
			layer:     sr.layer,
			inDegree:  sr.inDeg,
			outDegree: sr.outDeg,
		}
		for _, c := range children {
			if c.Type == dna.ChildAnnotation {
				sn.annotations = append(sn.annotations, c.Name)
			}
			if c.Type == dna.ChildParam {
				sn.paramCount++
			}
			if c.Type == dna.ChildReturns {
				sn.returnCount++
			}
		}
		sn.childCount = len(children)

		fp := computeFingerprint(sn, maxIn, maxOut)
		blob := floatsToBytes(fp)

		if _, err := stmt.ExecContext(ctx, sr.id, blob); err != nil {
			return fmt.Errorf("upsert embedding for node %d: %w", sr.id, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit embeddings: %w", err)
	}
	return nil
}
