package analyzer

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// childrenOf returns the names of a node's children of a given child type.
func childrenOf(node dna.ASTNode, childType string) []string {
	var out []string
	for _, c := range node.Children {
		if c.Type == childType {
			out = append(out, c.Name)
		}
	}
	return out
}

func nodeByTypeName(sf *dna.SourceFile, nodeType, name string) (dna.ASTNode, bool) {
	for _, n := range sf.AST {
		if n.Type == nodeType && n.Name == name {
			return n, true
		}
	}
	return dna.ASTNode{}, false
}

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	return path
}

const javaEnrichmentFixture = `package com.acme.order;

import com.acme.order.OrderRepository;
import java.util.Optional;

@Service
public class OrderService extends BaseService implements Auditable {

    @Autowired
    private OrderRepository repo;

    private String name;

    public OrderService(OrderRepository repo) {
        this.repo = repo;
    }

    @Transactional
    public Optional<Order> findById(Long id) {
        return repo.findById(id);
    }

    public void purge() {
    }
}
`

func TestJavaAnalyzer_EnrichesSignaturesAndTypes(t *testing.T) {
	path := writeTempFile(t, "OrderService.java", javaEnrichmentFixture)

	sf, err := AnalyzeFile(path)
	if err != nil {
		t.Fatalf("AnalyzeFile: %v", err)
	}

	class, ok := nodeByTypeName(sf, "class", "OrderService")
	if !ok {
		t.Fatalf("class node missing: %+v", sf.AST)
	}

	if anns := childrenOf(class, dna.ChildAnnotation); len(anns) != 1 || anns[0] != "Service" {
		t.Errorf("class annotations = %v, want [Service]", anns)
	}
	if ext := childrenOf(class, dna.ChildExtends); len(ext) != 1 || ext[0] != "BaseService" {
		t.Errorf("extends = %v, want [BaseService]", ext)
	}
	if impl := childrenOf(class, dna.ChildImplements); len(impl) != 1 || impl[0] != "Auditable" {
		t.Errorf("implements = %v, want [Auditable]", impl)
	}

	field, ok := nodeByTypeName(sf, "field", "repo")
	if !ok {
		t.Fatalf("field node missing: %+v", sf.AST)
	}
	if ft := childrenOf(field, dna.ChildFieldType); len(ft) != 1 || ft[0] != "OrderRepository" {
		t.Errorf("field_type = %v, want [OrderRepository]", ft)
	}
	if anns := childrenOf(field, dna.ChildAnnotation); len(anns) != 1 || anns[0] != "Autowired" {
		t.Errorf("field annotations = %v, want [Autowired]", anns)
	}

	method, ok := nodeByTypeName(sf, "method", "findById")
	if !ok {
		t.Fatalf("method node missing: %+v", sf.AST)
	}
	if params := childrenOf(method, dna.ChildParam); len(params) != 1 || params[0] != "Long" {
		t.Errorf("method params = %v, want [Long]", params)
	}
	if ret := childrenOf(method, dna.ChildReturns); len(ret) != 1 || ret[0] != "Optional<Order>" {
		t.Errorf("method returns = %v, want [Optional<Order>]", ret)
	}
	if anns := childrenOf(method, dna.ChildAnnotation); len(anns) != 1 || anns[0] != "Transactional" {
		t.Errorf("method annotations = %v, want [Transactional]", anns)
	}

	ctor, ok := nodeByTypeName(sf, "constructor", "OrderService")
	if !ok {
		t.Fatalf("constructor node missing: %+v", sf.AST)
	}
	if params := childrenOf(ctor, dna.ChildParam); len(params) != 1 || params[0] != "OrderRepository" {
		t.Errorf("constructor params = %v, want [OrderRepository]", params)
	}

	voidMethod, ok := nodeByTypeName(sf, "method", "purge")
	if !ok {
		t.Fatalf("purge method missing")
	}
	if params := childrenOf(voidMethod, dna.ChildParam); len(params) != 0 {
		t.Errorf("purge params = %v, want none", params)
	}
	if ret := childrenOf(voidMethod, dna.ChildReturns); len(ret) != 1 || ret[0] != "void" {
		t.Errorf("purge returns = %v, want [void]", ret)
	}
}

const goEnrichmentFixture = `package store

import (
	"context"
	"database/sql"
)

type Store struct {
	db   *sql.DB
	name string
}

func (s *Store) GetCallers(ctx context.Context, symbol string) ([]string, error) {
	return nil, nil
}

func NewStore(path string) (*Store, error) {
	return nil, nil
}
`

func TestGoAnalyzer_EnrichesSignaturesAndTypes(t *testing.T) {
	path := writeTempFile(t, "store.go", goEnrichmentFixture)

	sf, err := NewGoAnalyzer().AnalyzeFile(path)
	if err != nil {
		t.Fatalf("AnalyzeFile: %v", err)
	}

	strct, ok := nodeByTypeName(sf, "struct_or_interface", "Store")
	if !ok {
		t.Fatalf("struct node missing: %+v", sf.AST)
	}
	fieldTypes := childrenOf(strct, dna.ChildFieldType)
	if len(fieldTypes) != 2 || fieldTypes[0] != "*sql.DB" || fieldTypes[1] != "string" {
		t.Errorf("struct field types = %v, want [*sql.DB string]", fieldTypes)
	}

	method, ok := nodeByTypeName(sf, "function", "Method:GetCallers")
	if !ok {
		t.Fatalf("method node missing: %+v", sf.AST)
	}
	if recv := childrenOf(method, dna.ChildReceiver); len(recv) != 1 || recv[0] != "Store" {
		t.Errorf("receiver = %v, want [Store]", recv)
	}
	params := childrenOf(method, dna.ChildParam)
	if len(params) != 2 || params[0] != "context.Context" || params[1] != "string" {
		t.Errorf("params = %v, want [context.Context string]", params)
	}
	if ret := childrenOf(method, dna.ChildReturns); len(ret) != 1 || ret[0] != "[]string,error" {
		t.Errorf("returns = %v, want [[]string,error]", ret)
	}

	fn, ok := nodeByTypeName(sf, "function", "NewStore")
	if !ok {
		t.Fatalf("free function missing")
	}
	if recv := childrenOf(fn, dna.ChildReceiver); len(recv) != 0 {
		t.Errorf("free function must have no receiver, got %v", recv)
	}
	if params := childrenOf(fn, dna.ChildParam); len(params) != 1 || params[0] != "string" {
		t.Errorf("params = %v, want [string]", params)
	}
	if ret := childrenOf(fn, dna.ChildReturns); len(ret) != 1 || ret[0] != "*Store,error" {
		t.Errorf("returns = %v, want [*Store,error]", ret)
	}
}
