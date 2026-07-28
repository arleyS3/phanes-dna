package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

// serve must bind to the project of the CURRENT directory.
//
// It used to take projects[0], so any extra row in the database hijacked the
// server. Found while verifying MCP activation: a stray project named "--help"
// (created because `analyze --help` treated the flag as a path) sorted first, so
// every tool answered from an empty project and the file watcher pointed at a
// directory that does not exist.
func TestResolveServeProjectPrefersTheCurrentDirectory(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()

	// Stray row that sorts first.
	strayRoot := filepath.Join(t.TempDir(), "--help")
	if _, err := st.InsertProject(ctx, &dna.Project{Name: "--help", RootPath: strayRoot}); err != nil {
		t.Fatalf("insert stray project: %v", err)
	}

	// The project matching the working directory.
	realRoot := t.TempDir()
	realID, err := st.InsertProject(ctx, &dna.Project{Name: "real", RootPath: realRoot})
	if err != nil {
		t.Fatalf("insert real project: %v", err)
	}

	gotID, gotPath := resolveServeProject(ctx, st, realRoot)

	if gotID != realID {
		t.Errorf("project id = %d, want %d (the project of the working directory)", gotID, realID)
	}
	if gotPath != realRoot {
		t.Errorf("project path = %q, want %q", gotPath, realRoot)
	}
}

// With no indexed project for the working directory, serve must still start and
// watch the working directory rather than some unrelated path.
func TestResolveServeProjectFallsBackToTheWorkingDirectory(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	otherRoot := t.TempDir()
	if _, err := st.InsertProject(ctx, &dna.Project{Name: "other", RootPath: otherRoot}); err != nil {
		t.Fatalf("insert other project: %v", err)
	}

	cwd := t.TempDir()
	_, gotPath := resolveServeProject(ctx, st, cwd)

	if gotPath != cwd {
		t.Errorf("watcher path = %q, want the working directory %q", gotPath, cwd)
	}
}

// An empty database must not crash startup.
func TestResolveServeProjectOnEmptyStore(t *testing.T) {
	st, err := store.NewStore(":memory:")
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cwd := t.TempDir()
	gotID, gotPath := resolveServeProject(context.Background(), st, cwd)

	if gotPath != cwd {
		t.Errorf("watcher path = %q, want %q", gotPath, cwd)
	}
	if gotID <= 0 {
		t.Errorf("project id = %d, want a usable positive default", gotID)
	}
}
