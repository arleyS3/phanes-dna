package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

func TestTemporalGraph_DetectCyclesAndDegradation(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	projID, err := st.InsertProject(ctx, &dna.Project{
		Name:       "test-project",
		RootPath:   ".",
		DetectedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}

	// 1. Insert files and nodes
	file1ID, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "src/service.go", Layers: []string{"service"}})
	if err != nil {
		t.Fatalf("insert file1: %v", err)
	}
	file2ID, err := st.InsertSourceFile(ctx, projID, &dna.SourceFile{Path: "src/repo.go", Layers: []string{"repository"}})
	if err != nil {
		t.Fatalf("insert file2: %v", err)
	}

	// Nodes for A and B
	nodeAID, err := st.InsertASTNode(ctx, file1ID, nil, &dna.ASTNode{Type: "class", Name: "ServiceA", Line: 10})
	if err != nil {
		t.Fatalf("insert node A: %v", err)
	}
	nodeBID, err := st.InsertASTNode(ctx, file2ID, nil, &dna.ASTNode{Type: "class", Name: "RepoB", Line: 20})
	if err != nil {
		t.Fatalf("insert node B: %v", err)
	}

	// Dependency A -> B (allowed)
	_, err = st.RawDB().ExecContext(ctx, `
		INSERT INTO dependencies (src_node_id, tgt_node_id, dep_type, confidence) VALUES (?, ?, 'uses', 1.0)
	`, nodeAID, nodeBID)
	if err != nil {
		t.Fatalf("insert dep A->B: %v", err)
	}

	// Create first checkpoint
	err = st.CreateCheckpoint(ctx, projID, "cp1")
	if err != nil {
		t.Fatalf("create checkpoint 1: %v", err)
	}

	// 2. Introduce a new dependency B -> A (creates a cycle)
	_, err = st.RawDB().ExecContext(ctx, `
		INSERT INTO dependencies (src_node_id, tgt_node_id, dep_type, confidence) VALUES (?, ?, 'uses', 1.0)
	`, nodeBID, nodeAID)
	if err != nil {
		t.Fatalf("insert dep B->A: %v", err)
	}

	// Detect cycles
	cycles, err := st.DetectCycles(ctx, projID)
	if err != nil {
		t.Fatalf("detect cycles: %v", err)
	}

	if len(cycles) != 1 {
		t.Errorf("expected exactly 1 cycle, got %d", len(cycles))
	} else {
		normalized := store.NormalizeCycle(cycles[0])
		if normalized != "RepoB -> ServiceA" && normalized != "ServiceA -> RepoB" {
			t.Errorf("unexpected cycle path: %s", normalized)
		}
	}

	// Compare degradation: cp1 doesn't have the B -> A dependency, so this creates a new cycle.
	degradations, err := st.CompareDegradation(ctx, projID)
	if err != nil {
		t.Fatalf("compare degradation: %v", err)
	}

	foundCycleDegradation := false
	for _, deg := range degradations {
		if len(deg) > 0 && (deg == "New dependency cycle introduced: RepoB -> ServiceA" || deg == "New dependency cycle introduced: ServiceA -> RepoB") {
			foundCycleDegradation = true
		}
	}
	if !foundCycleDegradation {
		t.Errorf("expected degradation to report the new cycle, got: %v", degradations)
	}

	// Create second checkpoint
	err = st.CreateCheckpoint(ctx, projID, "cp2")
	if err != nil {
		t.Fatalf("create checkpoint 2: %v", err)
	}

	// Calculate Heatmap
	heatmap, err := st.GetDependencyHeatmap(ctx, projID)
	if err != nil {
		t.Fatalf("get heatmap: %v", err)
	}

	// Check if B -> A is in the heatmap as a changed dependency
	count, exists := heatmap["RepoB -> ServiceA"]
	if !exists || count != 1 {
		t.Errorf("expected RepoB -> ServiceA to have 1 change in heatmap, got exists=%t count=%d", exists, count)
	}
}
