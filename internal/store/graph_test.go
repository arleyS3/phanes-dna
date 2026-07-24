package store_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

type edge struct {
	src        string
	tgt        string
	depType    string
	confidence float64
}

// javaFixtures is a miniature Spring Boot project. Note the comment and string
// literal in OrderController: the retired regex resolver turned those into edges.
var javaFixtures = map[string]string{
	"src/controller/OrderController.java": `package com.acme.controller;

import com.acme.service.OrderService;

// Mentions OrderRepository and Order in a comment only.
@RestController
public class OrderController {

    @Autowired
    private OrderService service;

    @GetMapping("/orders")
    public String list() {
        return "OrderRepository";
    }
}
`,
	"src/service/OrderService.java": `package com.acme.service;

import com.acme.repo.OrderRepository;

@Service
public class OrderService extends BaseService implements Auditable {

    private final OrderRepository repo;

    public OrderService(OrderRepository repo) {
        this.repo = repo;
    }

    public void configure(Helper helper) {
    }
}
`,
	"src/service/BaseService.java": `package com.acme.service;

public class BaseService {
}
`,
	"src/service/Auditable.java": `package com.acme.service;

public interface Auditable {
}
`,
	"src/service/Helper.java": `package com.acme.service;

public class Helper {
}
`,
	"src/repo/OrderRepository.java": `package com.acme.repo;

@Repository
public interface OrderRepository {
}
`,
	"src/domain/Order.java": `package com.acme.domain;

@Entity
public class Order {
}
`,
	"src/report/OrderReport.java": `package com.acme.report;

import com.acme.repo.OrderRepository;

public class OrderReport {

    private Order pending;

    public OrderRepository source() {
        return null;
    }
}
`,
	"src/util/Holder.java": `package com.acme.util;

import com.acme.repo.OrderRepository;

class First {
}

class Second {

    private OrderRepository repo;
}
`,
}

// indexFixtures writes the fixtures to disk, analyzes them and stores the result,
// mirroring what `phanes-dna analyze` does.
func indexFixtures(t *testing.T, st *store.Store, fixtures map[string]string) (int64, string) {
	t.Helper()

	root := t.TempDir()
	ctx := context.Background()

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "fixture", RootPath: root})
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}

	registry := analyzer.NewRegistry()

	for rel, content := range fixtures {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write fixture: %v", err)
		}

		anal := registry.GetAnalyzer(full)
		if anal == nil {
			t.Fatalf("no analyzer for %s", rel)
		}
		sf, err := anal.AnalyzeFile(full)
		if err != nil {
			t.Fatalf("analyze %s: %v", rel, err)
		}
		sf.Path = rel

		fileID, err := st.InsertSourceFile(ctx, projID, sf)
		if err != nil {
			t.Fatalf("insert source file: %v", err)
		}
		for i := range sf.AST {
			if _, err := st.InsertASTNode(ctx, fileID, nil, &sf.AST[i]); err != nil {
				t.Fatalf("insert ast node: %v", err)
			}
		}
	}

	return projID, root
}

func readEdges(t *testing.T, st *store.Store, projectID int64) []edge {
	t.Helper()

	rows, err := st.RawDB().QueryContext(context.Background(), `
		SELECT s.name, tg.name, d.dep_type, d.confidence
		FROM dependencies d
		JOIN ast_nodes s ON d.src_node_id = s.id
		JOIN ast_nodes tg ON d.tgt_node_id = tg.id
		JOIN source_files sf ON s.file_id = sf.id
		WHERE sf.project_id = ?`, projectID)
	if err != nil {
		t.Fatalf("read edges: %v", err)
	}
	defer rows.Close()

	var edges []edge
	for rows.Next() {
		var e edge
		if err := rows.Scan(&e.src, &e.tgt, &e.depType, &e.confidence); err != nil {
			t.Fatalf("scan edge: %v", err)
		}
		edges = append(edges, e)
	}
	return edges
}

func findEdge(edges []edge, src, tgt string) (edge, bool) {
	for _, e := range edges {
		if e.src == src && e.tgt == tgt {
			return e, true
		}
	}
	return edge{}, false
}

func buildFixtureGraph(t *testing.T) (*store.Store, int64, []edge) {
	t.Helper()

	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	projID, _ := indexFixtures(t, st, javaFixtures)

	if err := st.BuildSemanticGraph(context.Background(), projID); err != nil {
		t.Fatalf("BuildSemanticGraph: %v", err)
	}

	return st, projID, readEdges(t, st, projID)
}

func TestBuildSemanticGraph_AutowiredFieldYieldsInjects(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	e, ok := findEdge(edges, "OrderController", "OrderService")
	if !ok {
		t.Fatalf("missing OrderController -> OrderService edge, got %+v", edges)
	}
	if e.depType != "injects" {
		t.Errorf("dep_type = %q, want injects", e.depType)
	}
	if e.confidence != 1.0 {
		t.Errorf("confidence = %v, want 1.0", e.confidence)
	}
}

func TestBuildSemanticGraph_ConstructorInjectionYieldsInjects(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	e, ok := findEdge(edges, "OrderService", "OrderRepository")
	if !ok {
		t.Fatalf("missing OrderService -> OrderRepository edge, got %+v", edges)
	}
	if e.depType != "injects" {
		t.Errorf("dep_type = %q, want injects (injection outranks persistence)", e.depType)
	}
}

func TestBuildSemanticGraph_CommentAndStringMentionsProduceNoEdges(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	if e, ok := findEdge(edges, "OrderController", "OrderRepository"); ok {
		t.Errorf("comment/string mention must not create an edge, got %+v", e)
	}
	if e, ok := findEdge(edges, "OrderController", "Order"); ok {
		t.Errorf("comment mention must not create an edge, got %+v", e)
	}
}

func TestBuildSemanticGraph_UnimportedTypeIsNotResolved(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	if e, ok := findEdge(edges, "OrderReport", "Order"); ok {
		t.Errorf("OrderReport does not import com.acme.domain.Order, got edge %+v", e)
	}
}

func TestBuildSemanticGraph_SamePackageResolvesWithoutImport(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	if _, ok := findEdge(edges, "OrderService", "Helper"); !ok {
		t.Errorf("same-package reference must resolve without an import, got %+v", edges)
	}
}

func TestBuildSemanticGraph_SupertypeEdges(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	base, ok := findEdge(edges, "OrderService", "BaseService")
	if !ok || base.depType != "extends" {
		t.Errorf("expected extends edge to BaseService, got %+v (all: %+v)", base, edges)
	}
	aud, ok := findEdge(edges, "OrderService", "Auditable")
	if !ok || aud.depType != "implements" {
		t.Errorf("expected implements edge to Auditable, got %+v", aud)
	}
}

func TestBuildSemanticGraph_PersistsWhenTargetIsRepository(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	e, ok := findEdge(edges, "OrderReport", "OrderRepository")
	if !ok {
		t.Fatalf("missing OrderReport -> OrderRepository edge, got %+v", edges)
	}
	if e.depType != "persists" {
		t.Errorf("dep_type = %q, want persists", e.depType)
	}
	if e.confidence != 0.95 {
		t.Errorf("confidence = %v, want 0.95", e.confidence)
	}
}

func TestBuildSemanticGraph_UsesForPlainReference(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	e, ok := findEdge(edges, "OrderService", "Helper")
	if !ok {
		t.Fatalf("missing OrderService -> Helper edge, got %+v", edges)
	}
	if e.depType != "uses" {
		t.Errorf("dep_type = %q, want uses (method parameters are not injection)", e.depType)
	}
	if e.confidence != 0.9 {
		t.Errorf("confidence = %v, want 0.9", e.confidence)
	}
}

func TestBuildSemanticGraph_EnclosingTypeAttribution(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	if _, ok := findEdge(edges, "Second", "OrderRepository"); !ok {
		t.Errorf("member must be attributed to the second type in the file, got %+v", edges)
	}
	if e, ok := findEdge(edges, "First", "OrderRepository"); ok {
		t.Errorf("first type must own no members, got %+v", e)
	}
}

func TestBuildSemanticGraph_ExposesControllerEndpoints(t *testing.T) {
	_, _, edges := buildFixtureGraph(t)

	e, ok := findEdge(edges, "OrderController", "list")
	if !ok {
		t.Fatalf("missing exposes edge to the mapped method, got %+v", edges)
	}
	if e.depType != "exposes" {
		t.Errorf("dep_type = %q, want exposes", e.depType)
	}
}

func TestBuildSemanticGraph_IdempotentRebuild(t *testing.T) {
	st, projID, first := buildFixtureGraph(t)

	if err := st.BuildSemanticGraph(context.Background(), projID); err != nil {
		t.Fatalf("second BuildSemanticGraph: %v", err)
	}

	second := readEdges(t, st, projID)
	if len(second) != len(first) {
		t.Fatalf("edge count changed on rebuild: %d then %d", len(first), len(second))
	}
}

func TestBuildSemanticGraph_ConfidenceColumnDefaultsForLegacyRows(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "legacy", RootPath: "."})
	fileID, _ := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "A.java"})
	src, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "class", Name: "A", Line: 1})
	tgt, _ := st.InsertASTNode(ctx, fileID, nil, &dna.ASTNode{Type: "class", Name: "B", Line: 20})

	// A row written the legacy way, without the confidence column.
	if _, err := st.RawDB().ExecContext(ctx,
		"INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)", src, tgt, "uses"); err != nil {
		t.Fatalf("legacy insert failed: %v", err)
	}

	var confidence float64
	if err := st.RawDB().QueryRowContext(ctx,
		"SELECT confidence FROM dependencies WHERE src_node_id = ?", src).Scan(&confidence); err != nil {
		t.Fatalf("read confidence: %v", err)
	}
	if confidence != 1.0 {
		t.Errorf("legacy row confidence = %v, want 1.0 default", confidence)
	}
}
