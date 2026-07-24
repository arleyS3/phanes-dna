package store_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

var testFixtures = map[string]string{
	"src/controller/OrderController.java": `package com.acme.controller;
import com.acme.service.OrderService;

@RestController
public class OrderController {
    @Autowired
    private OrderService service;
}
`,
	"src/service/OrderService.java": `package com.acme.service;
import com.acme.repo.OrderRepository;

@Service
public class OrderService {
    @Autowired
    private OrderRepository repo;
}
`,
	"src/repo/OrderRepository.java": `package com.acme.repo;

@Repository
public interface OrderRepository {
}
`,
}

func indexFixturesWithChunks(t *testing.T, st *store.Store, fixtures map[string]string) int64 {
	t.Helper()

	root := t.TempDir()
	ctx := context.Background()

	projID, err := st.InsertProject(ctx, &dna.Project{Name: "fixture-proj", RootPath: root})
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
		for idx, card := range dna.CardsFromFile(sf) {
			_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
				FilePath:  rel,
				StartLine: idx,
				EndLine:   card.Line,
				Content:   dna.PackCards([]dna.SymbolCard{card}),
			})
		}
	}

	return projID
}

func TestPredictionTableAndStore(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, _ := st.InsertProject(ctx, &dna.Project{Name: "test-proj", RootPath: "/tmp/test-proj"})

	err = st.SavePredictedBundle(ctx, projID, "src/controller/OrderController.java", "F:src/controller/OrderController.java\nC:OrderController")
	if err != nil {
		t.Fatalf("SavePredictedBundle failed: %v", err)
	}

	bundle, err := st.GetPredictedBundle(ctx, projID, "src/controller/OrderController.java")
	if err != nil {
		t.Fatalf("GetPredictedBundle failed: %v", err)
	}
	if !strings.Contains(bundle, "OrderController") {
		t.Errorf("expected bundle to contain OrderController, got %q", bundle)
	}
}

func TestPredictContextBundle(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer st.Close()

	projID := indexFixturesWithChunks(t, st, testFixtures)
	ctx := context.Background()

	if err := st.BuildSemanticGraph(ctx, projID); err != nil {
		t.Fatalf("BuildSemanticGraph: %v", err)
	}

	bundle, err := st.PredictContextBundle(ctx, projID, "src/controller/OrderController.java", 800)
	if err != nil {
		t.Fatalf("PredictContextBundle failed: %v", err)
	}

	if !strings.Contains(bundle, "OrderService") {
		t.Errorf("predicted bundle should contain OrderService, got %s", bundle)
	}
	if !strings.Contains(bundle, "OrderRepository") {
		t.Errorf("predicted bundle should contain OrderRepository, got %s", bundle)
	}
}
