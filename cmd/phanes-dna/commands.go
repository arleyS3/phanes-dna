package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/arleyS3/phanes-dna/internal/config"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/indexer"
	"github.com/arleyS3/phanes-dna/internal/observability"
	"github.com/arleyS3/phanes-dna/internal/rulestest"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/arleyS3/phanes-dna/internal/watcher"
)

func runWatch(st *store.Store) {
	targetDir := "."
	if len(os.Args) > 2 {
		targetDir = os.Args[2]
	}

	absPath, err := filepath.Abs(targetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Invalid path: %v\n", err)
		os.Exit(1)
	}

	ctx := context.Background()
	proj, err := st.GetProjectByPath(ctx, absPath)
	if err != nil || proj == nil {
		projName := filepath.Base(absPath)
		projID, err := st.InsertProject(ctx, &dna.Project{
			Name:       projName,
			RootPath:   absPath,
			DetectedAt: time.Now(),
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to register project for watching: %v\n", err)
			os.Exit(1)
		}
		proj = &dna.Project{ID: projID, RootPath: absPath, Name: projName}
	}

	fmt.Printf("🔮 Starting Phanes Context Telepathy Watcher on %s...\n", absPath)

	w, err := watcher.NewWatcher(absPath, func(path string) {
		fmt.Printf("📝 Detected change: %s. Re-indexing & pre-warming bundle...\n", filepath.Base(path))
		if err := watcher.IncrementalIndex(ctx, st, proj.ID, path); err != nil {
			fmt.Fprintf(os.Stderr, "  ⚠️ Incremental index failed: %v\n", err)
		} else {
			fmt.Printf("  ✅ Done!\n")
		}
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to initialize watcher: %v\n", err)
		os.Exit(1)
	}

	if err := w.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Watcher stopped with error: %v\n", err)
		os.Exit(1)
	}
}

func runCreateCheckpoint(st *store.Store, name string) {
	ctx := context.Background()
	proj, err := st.GetProjectByPath(ctx, ".")
	if err != nil || proj == nil {
		projs, _ := st.ListProjects(ctx)
		if len(projs) > 0 {
			proj = projs[0]
		} else {
			fmt.Println("❌ No project analyzed yet. Please run 'phanes-dna analyze' first.")
			os.Exit(1)
		}
	}
	if err := st.CreateCheckpoint(ctx, proj.ID, name); err != nil {
		fmt.Printf("❌ Failed to create checkpoint: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✅ Checkpoint '%s' created successfully for project '%s'!\n", name, proj.Name)
}

func runRestoreCheckpoint(st *store.Store, name string) {
	ctx := context.Background()
	proj, err := st.GetProjectByPath(ctx, ".")
	if err != nil || proj == nil {
		projs, _ := st.ListProjects(ctx)
		if len(projs) > 0 {
			proj = projs[0]
		} else {
			fmt.Println("❌ No project analyzed yet. Please run 'phanes-dna analyze' first.")
			os.Exit(1)
		}
	}
	if err := st.RestoreCheckpoint(ctx, proj.ID, name); err != nil {
		fmt.Printf("❌ Failed to restore checkpoint: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("✅ Project state successfully restored from checkpoint '%s'!\n", name)
}

func runListCheckpoints(st *store.Store) {
	ctx := context.Background()
	proj, err := st.GetProjectByPath(ctx, ".")
	if err != nil || proj == nil {
		projs, _ := st.ListProjects(ctx)
		if len(projs) > 0 {
			proj = projs[0]
		} else {
			fmt.Println("❌ No project analyzed yet. Please run 'phanes-dna analyze' first.")
			os.Exit(1)
		}
	}
	list, err := st.ListCheckpoints(ctx, proj.ID)
	if err != nil {
		fmt.Printf("❌ Failed to list checkpoints: %v\n", err)
		os.Exit(1)
	}
	if len(list) == 0 {
		fmt.Println("No checkpoints found.")
		return
	}
	fmt.Println("Saved Checkpoints:")
	for _, name := range list {
		fmt.Printf("- %s\n", name)
	}
}

func runReviewDegradation(st *store.Store) {
	ctx := context.Background()
	proj, err := st.GetProjectByPath(ctx, ".")
	if err != nil || proj == nil {
		projs, _ := st.ListProjects(ctx)
		if len(projs) > 0 {
			proj = projs[0]
		} else {
			fmt.Println("❌ No project analyzed yet. Please run 'phanes-dna analyze' first.")
			os.Exit(1)
		}
	}
	degradations, err := st.CompareDegradation(ctx, proj.ID)
	if err != nil {
		fmt.Printf("❌ Error checking degradation: %v\n", err)
		os.Exit(1)
	}
	if len(degradations) == 0 {
		fmt.Println("✅ No architectural degradation detected compared to the last checkpoint.")
		return
	}
	fmt.Println("🚨 ARCHITECTURAL DEGRADATION DETECTED:")
	for _, deg := range degradations {
		fmt.Printf("- %s\n", deg)
	}
}

func runHeatmap(st *store.Store) {
	ctx := context.Background()
	proj, err := st.GetProjectByPath(ctx, ".")
	if err != nil || proj == nil {
		projs, _ := st.ListProjects(ctx)
		if len(projs) > 0 {
			proj = projs[0]
		} else {
			fmt.Println("❌ No project analyzed yet. Please run 'phanes-dna analyze' first.")
			os.Exit(1)
		}
	}
	heatmap, err := st.GetDependencyHeatmap(ctx, proj.ID)
	if err != nil {
		fmt.Printf("❌ Error calculating heatmap: %v\n", err)
		os.Exit(1)
	}
	if len(heatmap) == 0 {
		fmt.Println("No dependency churn found. You need at least 2 checkpoints to compute the heatmap.")
		return
	}

	type entry struct {
		edge  string
		count int
	}
	var entries []entry
	for k, v := range heatmap {
		entries = append(entries, entry{k, v})
	}
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].count > entries[j].count
	})

	fmt.Println("🔥 DEPENDENCY HEATMAP (Edge Churn Frequency):")
	for _, e := range entries {
		fmt.Printf("  %d changes: %s\n", e.count, e.edge)
	}
}

func runAnalyzeConfigured(st *store.Store, cfg config.Config) {
	targetDir := "."
	if len(os.Args) > 2 {
		targetDir = os.Args[2]
	}
	absPath, err := filepath.Abs(targetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Invalid path: %v\n", err)
		os.Exit(1)
	}
	ctx := context.Background()
	project, err := st.GetProjectByPath(ctx, absPath)
	if err != nil || project == nil {
		projectID, err := st.InsertProject(ctx, &dna.Project{Name: filepath.Base(absPath), RootPath: absPath, DetectedAt: time.Now()})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to register project: %v\n", err)
			os.Exit(1)
		}
		project = &dna.Project{ID: projectID, RootPath: absPath, Name: filepath.Base(absPath)}
	} else {
		_ = st.UpdateProjectTimestamp(ctx, project.ID, time.Now())
	}

	fmt.Printf("🔍 Analyzing multi-stack project '%s' at %s with %d worker(s)...\n", project.Name, absPath, cfg.Analysis.ParallelWorkers)
	started := time.Now()
	result, err := indexer.Index(ctx, st, project.ID, absPath, indexer.Options{ExcludePatterns: cfg.Analysis.ExcludePatterns, ParallelWorkers: cfg.Analysis.ParallelWorkers})
	observability.Default().ObserveIndexing(time.Since(started))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Analysis failed: %v\n", err)
		os.Exit(1)
	}
	for _, parseErr := range result.ParseErrors {
		fmt.Fprintf(os.Stderr, "  ⚠️ %v\n", parseErr)
	}
	fmt.Printf("✅ Analysis complete. Indexed %d source file(s), skipped %d unchanged file(s), in %s.\n", result.IndexedFiles, result.SkippedFiles, time.Since(started).Round(time.Millisecond))
}

func runRuleTests() {
	path := filepath.Join(".phanes", "rules_test.yaml")
	if len(os.Args) > 2 {
		path = os.Args[2]
	}
	report, err := rulestest.RunFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Rule tests failed to run: %v\n", err)
		os.Exit(1)
	}
	for _, outcome := range report.Outcomes {
		status := "✅"
		if !outcome.Passed {
			status = "❌"
		}
		fmt.Printf("%s %s: expected failure=%t, detected=%t (%d violation(s))\n", status, outcome.Name, outcome.Expected, outcome.Detected, outcome.Violations)
	}
	if report.Failed() > 0 {
		fmt.Fprintf(os.Stderr, "%d rule test(s) failed.\n", report.Failed())
		os.Exit(1)
	}
	fmt.Printf("✅ %d rule test(s) passed.\n", len(report.Outcomes))
}
