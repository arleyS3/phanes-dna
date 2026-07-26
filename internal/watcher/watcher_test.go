package watcher_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/arleyS3/phanes-dna/internal/watcher"
)

func TestWatcherRecursiveRegistrationAndDebounce(t *testing.T) {
	t.Setenv("PHANES_WATCHER_MODE", "fsnotify")
	tempDir := t.TempDir()

	// Create subdirs
	subDir1 := filepath.Join(tempDir, "src", "main")
	if err := os.MkdirAll(subDir1, 0o755); err != nil {
		t.Fatalf("failed to create subdir: %v", err)
	}

	var mu sync.Mutex
	changedFiles := make(map[string]int)

	w, err := watcher.NewWatcher(tempDir, func(path string) {
		mu.Lock()
		defer mu.Unlock()
		changedFiles[path]++
	})
	if err != nil {
		t.Fatalf("failed to create watcher: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Start watcher in background
	go func() {
		if err := w.Start(ctx); err != nil {
			// can fail on shutdown, ignore
		}
	}()

	// Wait for watcher to start listening
	time.Sleep(100.0 * time.Millisecond)

	// Write to existing file in existing directory
	file1 := filepath.Join(subDir1, "OrderService.java")
	if err := os.WriteFile(file1, []byte("public class OrderService {}"), 0o644); err != nil {
		t.Fatalf("failed to write file: %v", err)
	}

	// Write to file multiple times rapidly to test debounce
	for i := 0; i < 5; i++ {
		if err := os.WriteFile(file1, []byte("public class OrderService {} // modify"), 0o644); err != nil {
			t.Fatalf("failed to write file: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Create a new subdirectory during watching
	subDir2 := filepath.Join(tempDir, "src", "controller")
	if err := os.MkdirAll(subDir2, 0o755); err != nil {
		t.Fatalf("failed to create subdir2: %v", err)
	}

	// Wait a bit for the new directory to be registered by fsnotify
	time.Sleep(150 * time.Millisecond)

	// Write to a file in the newly created subdirectory
	file2 := filepath.Join(subDir2, "OrderController.java")
	if err := os.WriteFile(file2, []byte("public class OrderController {}"), 0o644); err != nil {
		t.Fatalf("failed to write file2: %v", err)
	}

	// Wait for the debounced watcher triggers to finish
	time.Sleep(500 * time.Millisecond)

	mu.Lock()
	defer mu.Unlock()

	// Check if file1 changed (debounced, should be exactly 1 trigger, or at least >= 1 but small, definitely not 6)
	count1 := changedFiles[file1]
	if count1 == 0 {
		t.Errorf("expected file1 to be noticed by watcher")
	}
	if count1 > 2 {
		t.Errorf("expected debounce to limit triggers on file1, got %d", count1)
	}

	// Check if file2 changed (since the directory was dynamically added to watch)
	count2 := changedFiles[file2]
	if count2 == 0 {
		t.Errorf("expected file2 to be noticed by watcher (dynamic directory register failed)")
	}
}

func TestIncrementalIndex(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	tempDir := t.TempDir()

	projID, err := st.InsertProject(ctx, &dna.Project{
		Name:       "test-project",
		RootPath:   tempDir,
		DetectedAt: time.Now(),
	})
	if err != nil {
		t.Fatalf("insert project: %v", err)
	}

	// Write a file to watch
	filePath := filepath.Join(tempDir, "UserController.java")
	err = os.WriteFile(filePath, []byte(`package com.example;
public class UserController {
	public void listUsers() {}
}
`), 0o644)
	if err != nil {
		t.Fatalf("failed to write file: %v", err)
	}

	// Trigger incremental indexing manually to test the method
	err = watcher.IncrementalIndex(ctx, st, projID, filePath)
	if err != nil {
		t.Fatalf("IncrementalIndex failed: %v", err)
	}

	// Check if file was indexed (source_file, chunks, ast_nodes, predicted_bundles)
	files, err := st.GetSourceFilesByProject(ctx, projID)
	if err != nil {
		t.Fatalf("GetSourceFilesByProject: %v", err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 source file, got %d", len(files))
	}
	if files[0].Path != "UserController.java" {
		t.Errorf("expected rel path UserController.java, got %s", files[0].Path)
	}

	// Verify that predicted bundle table contains the cached result
	bundle, err := st.GetPredictedBundle(ctx, projID, "UserController.java")
	if err != nil {
		t.Fatalf("GetPredictedBundle failed: %v", err)
	}
	if !strings.Contains(bundle, "UserController") {
		t.Errorf("expected bundle to contain UserController, got %s", bundle)
	}
}
