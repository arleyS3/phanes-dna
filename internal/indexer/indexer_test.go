package indexer

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

func TestIndex_ExcludesPatternsAndIndexesConcurrently(t *testing.T) {
	root := t.TempDir()
	for path, content := range map[string]string{
		"service/main.go":      "package service\nfunc Run() {}\n",
		"service/main_test.go": "package service\nfunc TestRun() {}\n",
		"vendor/example.go":    "package vendor\nfunc Ignored() {}\n",
	} {
		full := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	projectID, err := st.InsertProject(context.Background(), &dna.Project{Name: "test", RootPath: root})
	if err != nil {
		t.Fatal(err)
	}
	result, err := Index(context.Background(), st, projectID, root, Options{ExcludePatterns: []string{"*_test.go", "vendor/"}, ParallelWorkers: 2})
	if err != nil {
		t.Fatal(err)
	}
	if result.IndexedFiles != 1 {
		t.Fatalf("expected one indexed file, got %#v", result)
	}
	indexed, err := st.GetIndexedFilesMap(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := indexed["service/main.go"]; !ok || len(indexed) != 1 {
		t.Fatalf("unexpected indexed files: %#v", indexed)
	}
}
