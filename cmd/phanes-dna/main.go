package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/config"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/doctor"
	"github.com/arleyS3/phanes-dna/internal/githooks"
	"github.com/arleyS3/phanes-dna/internal/indexer"
	"github.com/arleyS3/phanes-dna/internal/mcp"
	"github.com/arleyS3/phanes-dna/internal/observability"
	"github.com/arleyS3/phanes-dna/internal/rulestest"
	"github.com/arleyS3/phanes-dna/internal/setup"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/arleyS3/phanes-dna/internal/tui"
	"github.com/arleyS3/phanes-dna/internal/watcher"
	"github.com/charmbracelet/huh"
)

func main() {
	rootPath, err := filepath.Abs(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving project root: %v\n", err)
		os.Exit(1)
	}
	cfg, err := config.Load(rootPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading configuration: %v\n", err)
		os.Exit(1)
	}

	st, err := store.NewStore(cfg.Storage.DatabasePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error opening store: %v\n", err)
		os.Exit(1)
	}

	var command string
	if len(os.Args) < 2 {
		command = tui.RunInteractiveMenu()
	} else {
		command = os.Args[1]
	}

	if command == "exit" {
		fmt.Println("👋 Goodbye!")
		os.Exit(0)
	}

	switch command {
	case "analyze":
		runAnalyzeConfigured(st, cfg)
	case "watch":
		runWatch(st)
	case "serve":
		runServe(st, cfg)
	case "review":
		runReview(st, cfg)
	case "test-rules":
		runRuleTests()
	case "graph":
		runGraph(st)
	case "setup":
		runSetup()
	case "setup-rules":
		if err := setup.AskQuestionsAndGenerateRules(); err != nil {
			fmt.Fprintf(os.Stderr, "Rules setup failed: %v\n", err)
			os.Exit(1)
		}
	case "review-commit":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna review-commit <msg_file>")
			os.Exit(1)
		}
		rulesPath := filepath.Join(".", "PHANES_RULES.md")
		layerCtx := buildScopeLayerContext(st)
		if err := githooks.ValidateCommitMessageFromFile(os.Args[2], rulesPath, layerCtx); err != nil {
			fmt.Fprintf(os.Stderr, "❌ Phanes DNA: Commit validation error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	case "review-commit-sha":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna review-commit-sha <sha>")
			os.Exit(1)
		}
		rulesPath := filepath.Join(".", "PHANES_RULES.md")
		if err := githooks.ValidateCommitSha(os.Args[2], rulesPath); err != nil {
			fmt.Fprintf(os.Stderr, "❌ Phanes DNA: Commit validation error on SHA %s: %v\n", os.Args[2], err)
			os.Exit(1)
		}
		os.Exit(0)
	case "hooks":
		runHooks()
	case "doctor":
		doctor.RunDoctorChecks()
	case "tui":
		action := tui.RunInteractiveMenu()
		if action != "exit" {
			os.Args = []string{os.Args[0], action}
			main()
		}
	case "create-checkpoint":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna create-checkpoint <name>")
			os.Exit(1)
		}
		runCreateCheckpoint(st, os.Args[2])
	case "restore-checkpoint":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna restore-checkpoint <name>")
			os.Exit(1)
		}
		runRestoreCheckpoint(st, os.Args[2])
	case "list-checkpoints":
		runListCheckpoints(st)
	case "review-degradation":
		runReviewDegradation(st)
	case "heatmap":
		runHeatmap(st)
	case "version":
		fmt.Println("phanes-dna v0.5.0 (AI Agent Support + Call Graph)")
	default:
		printUsage()
		os.Exit(1)
	}
}

// buildScopeLayerContext resolves the current commit's staged/changed files
// via `git diff` and their architectural layers via the store's
// GetFileLayers, to power the optional, non-blocking scope-vs-layer
// cross-check in ValidateCommitMessageFromFile. It returns nil (skipping the
// cross-check silently) whenever git context or layer resolution is
// unavailable — this keeps the check strictly best-effort and never
// blocking on its own.
func buildScopeLayerContext(st *store.Store) *githooks.ScopeLayerContext {
	changedFiles := gitDiffCachedFiles()
	if len(changedFiles) == 0 {
		return nil
	}

	ctx := context.Background()
	absPath, err := filepath.Abs(".")
	if err != nil {
		return nil
	}

	proj, err := st.GetProjectByPath(ctx, absPath)
	if err != nil || proj == nil {
		return nil
	}

	fileLayers, err := st.GetFileLayers(ctx, proj.ID, changedFiles)
	if err != nil {
		return nil
	}

	return &githooks.ScopeLayerContext{
		ChangedFiles: changedFiles,
		FileLayers:   fileLayers,
	}
}

// gitDiffCachedFiles returns the list of staged file paths for the current
// commit (`git diff --cached --name-only`), or an empty slice if git is
// unavailable or the command fails.
func gitDiffCachedFiles() []string {
	cmd := exec.Command("git", "diff", "--cached", "--name-only")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files
}

func printUsage() {
	fmt.Println("Phanes DNA — Resident Software Architect for AI Agents")
	fmt.Println("\nUsage:")
	fmt.Println("  phanes-dna                   Launch interactive terminal UI menu")
	fmt.Println("  phanes-dna serve             Start MCP stdio server (for OpenCode, Codex, Antigravity, Kiro)")
	fmt.Println("  phanes-dna analyze [path]    Analyze project and build the call graph")
	fmt.Println("  phanes-dna watch [path]      Start recursive file watcher & predictive pre-warmer")
	fmt.Println("  phanes-dna setup [agent]     Install MCP server configuration in AI Agent editors")
	fmt.Println("  phanes-dna review [--strict] [--ci] [--dry-run]  Audit architecture without blocking in dry-run mode")
	fmt.Println("  phanes-dna test-rules [path]  Run YAML architecture rule fixtures (default .phanes/rules_test.yaml)")
	fmt.Println("  phanes-dna doctor            Execute environment health & ecosystem diagnostics")
	fmt.Println("  phanes-dna create-checkpoint <name> Save current dependency graph checkpoint")
	fmt.Println("  phanes-dna restore-checkpoint <name> Restore graph from a saved checkpoint")
	fmt.Println("  phanes-dna list-checkpoints  List all saved checkpoints")
	fmt.Println("  phanes-dna review-degradation Compare current architecture to last checkpoint")
	fmt.Println("  phanes-dna heatmap           Show heatmap of dependency changes over time")
	fmt.Println("  phanes-dna version           Show binary version")
}

func runAnalyze(st *store.Store) {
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
	projName := filepath.Base(absPath)
	var projID int64

	existingProj, err := st.GetProjectByPath(ctx, absPath)
	if err == nil && existingProj != nil {
		projID = existingProj.ID
		_ = st.UpdateProjectTimestamp(ctx, projID, time.Now())
	} else {
		projID, err = st.InsertProject(ctx, &dna.Project{
			Name:       projName,
			RootPath:   absPath,
			DetectedAt: time.Now(),
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to insert project: %v\n", err)
			os.Exit(1)
		}
	}

	indexedFiles, err := st.GetIndexedFilesMap(ctx, projID)
	if err != nil {
		indexedFiles = make(map[string]store.IndexedFileRecord)
	}

	visitedFiles := make(map[string]bool)

	fmt.Printf("🔍 Analyzing multi-stack project '%s' at %s...\n", projName, absPath)
	registry := analyzer.NewRegistry()
	filesCount := 0

	err = filepath.Walk(absPath, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}

		anal := registry.GetAnalyzer(path)
		if anal == nil {
			return nil
		}

		rel, _ := filepath.Rel(absPath, path)
		visitedFiles[rel] = true

		// Calculate file hash for incremental indexing check
		currentHash, err := calculateFileHash(path)
		if err != nil {
			fmt.Printf("  ⚠️ Failed to calculate hash for %s: %v\n", rel, err)
			return nil
		}

		if record, exists := indexedFiles[rel]; exists {
			if record.Hash == currentHash {
				// Hash matches, skip file re-indexing
				return nil
			}
			// Hash changed, remove old file info before inserting updated one
			if err := st.DeleteSourceFile(ctx, record.ID); err != nil {
				fmt.Printf("  ⚠️ Failed to delete old record for %s: %v\n", rel, err)
				return nil
			}
		}

		sf, err := anal.AnalyzeFile(path)
		if err != nil {
			fmt.Printf("  ⚠️ Failed to parse %s: %v\n", rel, err)
			return nil
		}
		sf.Path = rel
		sf.Hash = currentHash

		fileID, err := st.InsertSourceFile(ctx, projID, sf)
		if err != nil {
			return err
		}

		// Store AST nodes
		for _, node := range sf.AST {
			_, _ = st.InsertASTNode(ctx, fileID, nil, &node)
		}

		// Store one symbol-level context card per top-level symbol instead of the
		// whole file: this is what caps get_project_dna payloads (see
		// openspec/changes/context-telepathy-foundation).
		for idx, card := range dna.CardsFromFile(sf) {
			_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
				FilePath:  rel,
				StartLine: idx,
				EndLine:   card.Line,
				Content:   dna.PackCards([]dna.SymbolCard{card}),
			})
		}

		filesCount++
		return nil
	})

	if err != nil {
		fmt.Fprintf(os.Stderr, "Analysis failed: %v\n", err)
		os.Exit(1)
	}

	// Clean up files deleted on disk
	for relPath, record := range indexedFiles {
		if !visitedFiles[relPath] {
			fmt.Printf("🗑️ File deleted on disk, removing from database: %s\n", relPath)
			_ = st.DeleteSourceFile(ctx, record.ID)
		}
	}

	// Rebuild the semantic dependency graph from indexed AST data.
	fmt.Println("🔗 Building semantic dependency graph (import-scoped, annotation-aware)...")
	if err := st.BuildSemanticGraph(ctx, projID); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Failed to build semantic graph: %v\n", err)
	}
	fmt.Println("🧬 Building structural embeddings (64-dim fingerprints)...")
	if err := st.BuildStructuralEmbeddings(ctx, projID); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Failed to build structural embeddings: %v\n", err)
	}

	fmt.Printf("✅ Analysis complete. Indexed %d multi-stack source files into project ID %d.\n", filesCount, projID)
}

func runServe(st *store.Store, cfg config.Config) {
	ctx := context.Background()
	var healthServer *http.Server
	if cfg.Observability.ListenAddr != "" {
		healthServer = &http.Server{
			Addr: cfg.Observability.ListenAddr,
			Handler: observability.NewHTTPHandler(observability.Default(), func(ctx context.Context) error {
				return st.RawDB().PingContext(ctx)
			}),
		}
		go func() {
			if err := healthServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				fmt.Fprintf(os.Stderr, "Observability HTTP server stopped: %v\n", err)
			}
		}()
		defer healthServer.Shutdown(context.Background())
		fmt.Printf("📡 Health and Prometheus metrics available at %s/healthz and %s/metrics\n", cfg.Observability.ListenAddr, cfg.Observability.ListenAddr)
	}

	projects, err := st.ListProjects(ctx)
	var projID int64 = 1
	var projectPath string
	if err == nil && len(projects) > 0 {
		projID = projects[0].ID
		projectPath = projects[0].RootPath
	} else if absPath, errAbs := filepath.Abs("."); errAbs == nil {
		projectPath = absPath
	}
	if projectPath != "" {
		go func() {
			w, err := watcher.NewWatcher(projectPath, func(path string) {
				_ = watcher.IncrementalIndex(ctx, st, projID, path)
			})
			if err == nil {
				_ = w.Start(ctx)
			}
		}()
	}
	timeout, _ := cfg.TimeoutDuration()
	limit, _ := cfg.RateLimitPerMinute()
	if err := mcp.ServeStdioWithOptions(st, projID, mcp.ServerOptions{
		Timeout: timeout, RateLimitPerMinute: limit, ContextBudget: cfg.Context.Budget,
		Compression: dna.CompressionOptions{Language: cfg.Rules.Language, TechnicalTerms: cfg.Rules.TechnicalTerms}, Metrics: observability.Default(),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "MCP server stopped: %v\n", err)
		os.Exit(1)
	}
}

func runReview(st *store.Store, cfg config.Config) {
	fs := flag.NewFlagSet("review", flag.ExitOnError)
	strict := fs.Bool("strict", cfg.Rules.StrictMode, "Exit with non-zero code if architecture violations are found")
	ci := fs.Bool("ci", false, "Output GitHub Actions annotations format")
	dryRun := fs.Bool("dry-run", false, "Report violations without returning a blocking exit code")
	if len(os.Args) > 2 {
		fs.Parse(os.Args[2:])
	}

	ctx := context.Background()
	root, _ := filepath.Abs(".")
	violations, err := st.GetViolationsWithRuleFiles(ctx, cfg.CustomRulesAbsolutePath(root))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to fetch violations: %v\n", err)
		os.Exit(1)
	}
	if *dryRun {
		fmt.Println("ℹ️  DRY-RUN: findings are displayed but this command will not block execution.")
	}
	if len(violations) == 0 {
		fmt.Println("✅ No architecture violations found.")
		return
	}
	observability.Default().ObserveViolations(violations)
	compression := dna.CompressionOptions{Language: cfg.Rules.Language, TechnicalTerms: cfg.Rules.TechnicalTerms}
	if *ci {
		fmt.Printf("::group::Phanes DNA Review (%d violations)\n", len(violations))
		for _, violation := range violations {
			message := dna.CompressWithOptions(violation.Message, dna.Normal, compression).Text
			fmt.Printf("::error file=%s,title=%s::%s\n", violation.Location, violation.Rule, message)
		}
		fmt.Println("::endgroup::")
	} else {
		fmt.Printf("🚨 Found %d architecture violation(s):\n", len(violations))
		for index, violation := range violations {
			message := dna.CompressWithOptions(violation.Message, dna.Normal, compression).Text
			fmt.Printf(" [%d] %s: %s (%s)\n     Location: %s\n     Caveman Summary: %s\n", index+1, violation.Rule, violation.Message, violation.Severity, violation.Location, message)
		}
	}
	if !*dryRun && (*strict || *ci) {
		os.Exit(1)
	}
}

func runSetup() {
	var target string
	if len(os.Args) > 2 {
		target = os.Args[2]
	}

	if target == "rules" {
		if err := setup.AskQuestionsAndGenerateRules(); err != nil {
			fmt.Fprintf(os.Stderr, "Rules setup failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	var selectedAgents []string
	if target != "" && target != "all" {
		selectedAgents = []string{target}
	} else {
		// Run interactive multiselect TUI
		var err error
		selectedAgents, err = runInteractiveAgentSetupTUI()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Setup cancelled or failed: %v\n", err)
			os.Exit(1)
		}
	}

	if len(selectedAgents) == 0 {
		fmt.Println("No agents selected. Setup finished.")
		return
	}

	for _, agent := range selectedAgents {
		fmt.Printf("⚙️ Setting up Phanes DNA MCP stdio server for target '%s'...\n", agent)
		if err := setup.InstallMCPConfig(agent); err != nil {
			fmt.Fprintf(os.Stderr, "  ❌ Setup failed for %s: %v\n", agent, err)
		} else {
			fmt.Printf("  ✅ Setup complete for %s.\n", agent)
		}
	}
	fmt.Println("\n🚀 MCP Setup complete. Restart your AI assistants to auto-discover Phanes DNA tools.")
}

func runInteractiveAgentSetupTUI() ([]string, error) {
	var selected []string

	// Default to selecting all of them
	defaultSelected := []string{"claude", "cursor", "antigravity", "opencode", "amazonq", "kiro"}
	selected = defaultSelected

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title("🧬 Select AI coding agents to install Phanes DNA MCP server").
				Description("Use Space to toggle selection, Enter to confirm").
				Options(
					huh.NewOption("Claude Desktop (claude)", "claude"),
					huh.NewOption("Cursor Editor (cursor)", "cursor"),
					huh.NewOption("Antigravity CLI (antigravity)", "antigravity"),
					huh.NewOption("OpenCode (opencode)", "opencode"),
					huh.NewOption("Amazon Q (amazonq)", "amazonq"),
					huh.NewOption("Kiro IDE/CLI (kiro)", "kiro"),
				).
				Value(&selected),
		),
	)

	err := form.Run()
	if err != nil {
		return nil, err
	}
	return selected, nil
}

func runHooks() {
	if len(os.Args) < 3 {
		fmt.Println("Usage: phanes-dna hooks [install|uninstall] [type]")
		os.Exit(1)
	}

	sub := os.Args[2]
	gitDir, _ := os.Getwd()

	switch sub {
	case "install":
		hookType := "all"
		if len(os.Args) > 3 {
			hookType = os.Args[3]
		}
		if err := githooks.InstallHooks(gitDir, hookType); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to install hooks: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("🚀 Git hooks installed successfully.")
	case "uninstall":
		if err := githooks.UninstallHooks(gitDir); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to uninstall hooks: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Println("Unknown subcommand for hooks. Use install or uninstall.")
		os.Exit(1)
	}
}

// runGraph genera y guarda el diagrama de arquitectura interactivo (Mermaid) de las dependencias.
func runGraph(st *store.Store) {
	ctx := context.Background()
	absPath, err := filepath.Abs(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error al obtener la ruta absoluta: %v\n", err)
		os.Exit(1)
	}

	proj, err := st.GetProjectByPath(ctx, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: El proyecto no ha sido analizado aún. Ejecutá './phanes-dna analyze' primero.\n")
		os.Exit(1)
	}

	mermaidStr, err := st.GenerateMermaidGraph(ctx, proj.ID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error al generar el gráfico: %v\n", err)
		os.Exit(1)
	}

	// Estructurar el archivo Markdown de salida
	var mdContent strings.Builder
	mdContent.WriteString("# 🗺️ Mapa de Arquitectura\n\n")
	mdContent.WriteString("Este diagrama de arquitectura interactivo fue generado de forma automática por **Phanes DNA** a partir del análisis estático de las dependencias e importaciones de tu código fuente.\n\n")
	mdContent.WriteString("```mermaid\n")
	mdContent.WriteString(mermaidStr)
	mdContent.WriteString("```\n")

	outPath := "PHANES_ARCHITECTURE.md"
	if err := os.WriteFile(outPath, []byte(mdContent.String()), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error al escribir el archivo: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("✅ Mapa de arquitectura autogenerado con éxito en '%s'.\n", outPath)
}

func calculateFileHash(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := fnv.New64a()
	_, _ = h.Write(content)
	return hex.EncodeToString(h.Sum(nil)), nil
}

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
